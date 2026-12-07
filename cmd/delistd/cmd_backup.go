package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/backup"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/spf13/cobra"
)

func backupCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Make, list, check and restore encrypted backups",
		Long: `A backup is one encrypted file holding your history (the evidence for a
complaint), config.yaml, brokers.local.yaml and task screenshots. Set the
folder and the backup password in the web app (Settings > Data > Backups).

The backup password opens a backup on any computer. The mail passwords inside
config.yaml stay encrypted to this computer, so after restoring on another
one you enter them again.`,
	}
	now := &cobra.Command{
		Use:          "now",
		Short:        "Make a backup in the backup folder",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := makeBackup(resolveConfigPath(), time.Now())
			if err != nil {
				return err
			}
			fmt.Println("💾 Backup saved:", path)
			return nil
		},
	}
	list := &cobra.Command{
		Use:          "list",
		Short:        "List the backups in the backup folder",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(resolveConfigPath())
			if err != nil {
				return err
			}
			if cfg.Backup.Folder == "" {
				return errors.New("no backup folder set; choose one in Settings > Data > Backups")
			}
			items, err := backup.List(cfg.Backup.Folder)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				fmt.Println("No backups in", cfg.Backup.Folder)
				return nil
			}
			for _, b := range items {
				fmt.Printf("%s  %7.1f KB  %s\n", b.ModTime.Format("2006-01-02 15:04"), float64(b.Size)/1024, b.Path)
			}
			return nil
		},
	}
	check := &cobra.Command{
		Use:          "check <file>",
		Short:        "Open a backup with its password and list what it holds, without changing anything",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := readBackup(args[0])
			if err != nil {
				return err
			}
			printContents(c)
			return nil
		},
	}
	var yes bool
	restore := &cobra.Command{
		Use:   "restore <file>",
		Short: "Replace your current data with a backup's",
		Long: `Replaces history.db, config.yaml, brokers.local.yaml and screenshots with the
backup's. The current files are moved into a "before-restore-<time>" folder
next to them, not deleted. Stop 'delistd serve' and any scheduled run first.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := readBackup(args[0])
			if err != nil {
				return err
			}
			printContents(c)
			dir := filepath.Dir(resolveConfigPath())
			if !yes {
				fmt.Printf("\nThis replaces the data in %s with the backup's. Stop any running 'delistd serve' first.\nType yes to restore: ", dir)
				line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				if strings.TrimSpace(strings.ToLower(line)) != "yes" {
					fmt.Println("Nothing changed.")
					return nil
				}
			}
			aside, err := backup.Restore(c, dir, time.Now())
			if err != nil {
				return fmt.Errorf("%w (your previous files are in %s)", err, aside)
			}
			fmt.Println("✅ Restored. Your previous files are in", aside)
			fmt.Println("   On a different computer, enter your mail passwords again (delistd init, or Settings).")
			return nil
		},
	}
	restore.Flags().BoolVar(&yes, "yes", false, "Restore without asking")
	cmd.AddCommand(now, list, check, restore)
	return cmd
}

func readBackup(file string) (*backup.Contents, error) {
	pass, err := readSecret("Backup password: ")
	if err != nil {
		return nil, fmt.Errorf("can't ask for the backup password: %w", err)
	}
	return backup.Read(file, pass)
}

func printContents(c *backup.Contents) {
	fmt.Printf("Backup made %s by version %s, %d files:\n", c.Manifest.CreatedAt.Local().Format("2006-01-02 15:04"), c.Manifest.Version, len(c.Files))
	for _, f := range c.Manifest.Files {
		fmt.Printf("  %-40s %8.1f KB\n", f, float64(len(c.Files[f]))/1024)
	}
}

// makeBackup writes a backup with the configured folder and password and
// prunes the oldest beyond the keep count.
func makeBackup(cfgPath string, now time.Time) (string, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return "", err
	}
	if !cfg.Backup.Ready() {
		return "", errors.New("set a backup folder and password first, in Settings > Data > Backups")
	}
	pass, err := config.Reveal(cfg.Backup.Password)
	if err != nil {
		return "", err
	}
	store, err := openHistoryStore(history.DBPathFor(cfgPath))
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	path, err := backup.Create(filepath.Dir(cfgPath), cfg.Backup.Folder, pass, version, store.SnapshotTo, now)
	if err != nil {
		return "", err
	}
	if n, err := backup.Prune(cfg.Backup.Folder, cfg.Backup.Keep); err == nil && n > 0 {
		fmt.Printf("   Removed %d older backup(s), keeping the newest.\n", n)
	}
	return path, nil
}

// weeklyBackup is the scheduled run's backup: once the newest is a week old.
func weeklyBackup(cfg *config.Config, cfgPath string, now time.Time) error {
	if !cfg.Backup.Weekly || !cfg.Backup.Ready() || !backup.Due(cfg.Backup.Folder, 7*24*time.Hour, now) {
		return nil
	}
	path, err := makeBackup(cfgPath, now)
	if err != nil {
		return fmt.Errorf("weekly backup: %w", err)
	}
	fmt.Println("💾 Weekly backup saved:", path)
	return nil
}
