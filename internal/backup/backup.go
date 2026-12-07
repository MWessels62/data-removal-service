// Package backup makes and restores encrypted copies of everything Expunge
// keeps in its config directory: config.yaml, the history database (the
// evidence for a complaint), local broker additions and task screenshots.
//
// A backup is one file: a fixed header, then AES-256-GCM over a gzipped tar,
// under a key derived from a backup password with PBKDF2-SHA256. The key is
// deliberately not bound to this machine, so a backup opens on a new
// computer after this one is lost. The mail passwords inside config.yaml stay
// encrypted to this machine, so after restoring elsewhere they are entered
// again.
package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// header starts every backup file; it is also the GCM additional data, so a
// changed header fails decryption.
const header = "EXPUNGE-BACKUP v1\n"

const (
	// Ext names backup files.
	Ext       = ".expunge-backup"
	filePref  = "expunge-backup-"
	saltSize  = 16
	kdfRounds = 600_000
	// DefaultKeep is how many backups a folder keeps before the oldest go.
	DefaultKeep = 12
	// MinPasswordLen is the shortest backup password accepted.
	MinPasswordLen = 10
	manifestName   = "manifest.json"
	historyName    = "history.db"
	maxArchive     = 1 << 30 // refuse to unpack more than 1 GiB
)

// Files and folders copied from the config directory, besides history.db,
// which is snapshotted rather than copied so a running app can't tear it.
var plainFiles = []string{"config.yaml", "brokers.local.yaml", "brokers.yaml", "summary-state.json"}

const screenshotsDir = "screenshots"

// ErrWrongPassword means the password didn't open the backup (or the file
// was changed).
var ErrWrongPassword = errors.New("wrong backup password, or the file is damaged")

// ErrNoFolder means the backup folder, or the drive it is on, isn't there.
var ErrNoFolder = errors.New("the backup folder isn't there; if it is on an external drive, connect it and try again")

// Manifest describes a backup's contents.
type Manifest struct {
	CreatedAt time.Time `json:"created_at"`
	Version   string    `json:"version"`
	Files     []string  `json:"files"`
}

// Info is one backup file in a folder.
type Info struct {
	Name    string
	Path    string
	Size    int64
	ModTime time.Time
}

// Snapshot writes a consistent copy of the history database to dst.
type Snapshot func(dst string) error

// Create writes a backup of configDir into folder and returns its path.
// folder is created if its parent exists; a missing parent usually means an
// unplugged drive, and creating it would put the backup on the wrong disk.
func Create(configDir, folder, password, version string, snap Snapshot, now time.Time) (string, error) {
	if len(password) < MinPasswordLen {
		return "", fmt.Errorf("the backup password must be at least %d characters", MinPasswordLen)
	}
	if err := ensureFolder(folder); err != nil {
		return "", err
	}

	var arch bytes.Buffer
	gz := gzip.NewWriter(&arch)
	tw := tar.NewWriter(gz)
	m := Manifest{CreatedAt: now.UTC(), Version: version}

	add := func(name string, data []byte, mtime time.Time) error {
		m.Files = append(m.Files, name)
		return writeEntry(tw, name, data, mtime)
	}

	if snap != nil {
		tmp, err := os.CreateTemp(configDir, ".backup-snapshot-*.db")
		if err != nil {
			return "", fmt.Errorf("can't make a snapshot of the history: %w", err)
		}
		tmpName := tmp.Name()
		_ = tmp.Close()
		_ = os.Remove(tmpName) // VACUUM INTO wants a new file
		defer func() { _ = os.Remove(tmpName) }()
		if err := snap(tmpName); err != nil {
			return "", fmt.Errorf("can't make a snapshot of the history: %w", err)
		}
		data, err := os.ReadFile(tmpName)
		if err != nil {
			return "", err
		}
		if err := add(historyName, data, now); err != nil {
			return "", err
		}
	}
	for _, name := range plainFiles {
		data, err := os.ReadFile(filepath.Join(configDir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		st, _ := os.Stat(filepath.Join(configDir, name))
		if err := add(name, data, st.ModTime()); err != nil {
			return "", err
		}
	}
	shots := filepath.Join(configDir, screenshotsDir)
	err := filepath.WalkDir(shots, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipAll
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(configDir, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, _ := d.Info()
		return add(filepath.ToSlash(rel), data, info.ModTime())
	})
	if err != nil {
		return "", fmt.Errorf("can't read the screenshots: %w", err)
	}

	mj, _ := json.MarshalIndent(m, "", "  ")
	if err := writeEntry(tw, manifestName, mj, now); err != nil {
		return "", err
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}

	sealed := seal(arch.Bytes(), password)
	name := filePref + now.Format("2006-01-02-150405") + Ext
	dst := filepath.Join(folder, name)
	tmp := dst + ".partial"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return "", fmt.Errorf("can't write the backup: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("can't write the backup: %w", err)
	}
	return dst, nil
}

func ensureFolder(folder string) error {
	if folder == "" {
		return errors.New("choose a backup folder first")
	}
	if !filepath.IsAbs(folder) {
		return errors.New("the backup folder must be a full path, starting with /")
	}
	if st, err := os.Stat(folder); err == nil {
		if !st.IsDir() {
			return fmt.Errorf("%s is a file, not a folder", folder)
		}
		return nil
	}
	if st, err := os.Stat(filepath.Dir(folder)); err != nil || !st.IsDir() {
		return ErrNoFolder
	}
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("can't create the backup folder: %w", err)
	}
	return nil
}

func writeEntry(tw *tar.Writer, name string, data []byte, mtime time.Time) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: mtime, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func aead(password string, salt []byte) cipher.AEAD {
	key, _ := pbkdf2.Key(sha256.New, password, salt, kdfRounds, 32)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	return gcm
}

func seal(plain []byte, password string) []byte {
	salt := make([]byte, saltSize)
	_, _ = rand.Read(salt)
	gcm := aead(password, salt)
	nonce := make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	out := append([]byte(header), salt...)
	out = append(out, nonce...)
	return gcm.Seal(out, nonce, plain, []byte(header))
}

func open(data []byte, password string) ([]byte, error) {
	if !bytes.HasPrefix(data, []byte(header)) {
		return nil, errors.New("this isn't an Expunge backup file")
	}
	body := data[len(header):]
	if len(body) < saltSize+12 {
		return nil, ErrWrongPassword
	}
	gcm := aead(password, body[:saltSize])
	body = body[saltSize:]
	plain, err := gcm.Open(nil, body[:gcm.NonceSize()], body[gcm.NonceSize():], []byte(header))
	if err != nil {
		return nil, ErrWrongPassword
	}
	return plain, nil
}

// Contents is a decrypted backup.
type Contents struct {
	Manifest Manifest
	Files    map[string][]byte
}

// Read decrypts and unpacks a backup file without writing anything.
func Read(file, password string) (*Contents, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	plain, err := open(data, password)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, fmt.Errorf("damaged backup: %w", err)
	}
	tr := tar.NewReader(io.LimitReader(gz, maxArchive))
	c := &Contents{Files: map[string][]byte{}}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("damaged backup: %w", err)
		}
		if h.Typeflag != tar.TypeReg || !allowedName(h.Name) {
			return nil, fmt.Errorf("damaged backup: unexpected entry %q", h.Name)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("damaged backup: %w", err)
		}
		if h.Name == manifestName {
			if err := json.Unmarshal(b, &c.Manifest); err != nil {
				return nil, fmt.Errorf("damaged backup manifest: %w", err)
			}
			continue
		}
		c.Files[h.Name] = b
	}
	if c.Manifest.CreatedAt.IsZero() {
		return nil, errors.New("damaged backup: no manifest")
	}
	return c, nil
}

// allowedName accepts only the names Create writes, so a crafted archive
// can't write outside the config directory.
func allowedName(name string) bool {
	if name == manifestName || name == historyName || slices.Contains(plainFiles, name) {
		return true
	}
	rest, ok := strings.CutPrefix(name, screenshotsDir+"/")
	return ok && rest != "" && path.Clean(name) == name && !strings.Contains(name, "..") && !strings.Contains(name, "\\")
}

// Restore replaces the files in configDir with the backup's. Whatever was
// there first is moved into a "before-restore-<time>" folder beside them,
// never deleted. It returns that folder. Nothing else may have the history
// database open while it runs.
func Restore(c *Contents, configDir string, now time.Time) (string, error) {
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return "", err
	}
	aside := filepath.Join(configDir, "before-restore-"+now.Format("2006-01-02-150405"))
	if err := os.Mkdir(aside, 0o700); err != nil {
		return "", fmt.Errorf("can't set the current files aside: %w", err)
	}
	moveAside := []string{historyName, historyName + "-wal", historyName + "-shm", screenshotsDir}
	moveAside = append(moveAside, plainFiles...)
	for _, name := range moveAside {
		src := filepath.Join(configDir, name)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		if err := os.Rename(src, filepath.Join(aside, name)); err != nil {
			return aside, fmt.Errorf("can't set %s aside: %w", name, err)
		}
	}
	names := make([]string, 0, len(c.Files))
	for n := range c.Files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		dst := filepath.Join(configDir, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return aside, err
		}
		if err := os.WriteFile(dst, c.Files[n], 0o600); err != nil {
			return aside, fmt.Errorf("can't restore %s: %w", n, err)
		}
	}
	return aside, nil
}

// List returns the backups in folder, newest first. A missing folder is an
// empty list.
func List(folder string) ([]Info, error) {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), filePref) || !strings.HasSuffix(e.Name(), Ext) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Info{Name: e.Name(), Path: filepath.Join(folder, e.Name()), Size: info.Size(), ModTime: info.ModTime()})
	}
	// The name holds the creation time, so it sorts the same on every
	// filesystem (some external drives keep coarse modification times).
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// Prune deletes all but the newest keep backups in folder and returns how
// many it removed. Only files this package named are touched.
func Prune(folder string, keep int) (int, error) {
	if keep < 1 {
		keep = DefaultKeep
	}
	list, err := List(folder)
	if err != nil || len(list) <= keep {
		return 0, err
	}
	n := 0
	for _, b := range list[keep:] {
		if err := os.Remove(b.Path); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Due reports whether the newest backup in folder is older than every (or
// there is none).
func Due(folder string, every time.Duration, now time.Time) bool {
	list, err := List(folder)
	if err != nil || len(list) == 0 {
		return true
	}
	t, err := time.ParseInLocation("2006-01-02-150405", strings.TrimSuffix(strings.TrimPrefix(list[0].Name, filePref), Ext), now.Location())
	if err != nil {
		t = list[0].ModTime
	}
	return now.Sub(t) >= every-time.Hour
}
