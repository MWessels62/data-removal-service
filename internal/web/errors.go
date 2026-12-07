package web

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
)

// errorPageWriter holds back a plain-text error (from http.Error or a 404)
// so friendlyErrors can show it as a page instead.
type errorPageWriter struct {
	http.ResponseWriter
	code      int
	intercept bool
	buf       bytes.Buffer
}

func (e *errorPageWriter) WriteHeader(code int) {
	ct := e.Header().Get("Content-Type")
	if code >= 400 && (ct == "" || strings.HasPrefix(ct, "text/plain")) {
		e.intercept, e.code = true, code
		return
	}
	e.ResponseWriter.WriteHeader(code)
}

func (e *errorPageWriter) Write(b []byte) (int, error) {
	if e.intercept {
		return e.buf.Write(b)
	}
	return e.ResponseWriter.Write(b)
}

func (e *errorPageWriter) Unwrap() http.ResponseWriter { return e.ResponseWriter }

// friendlyErrors shows an error a page handler returned as text ("Response
// not found", a 404) inside the app's layout, with a way back. Only for a
// page a browser navigated to: htmx swaps, /api/ calls and static files
// keep their plain responses.
func (s *Server) friendlyErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || isHTMX(r) || strings.HasPrefix(r.URL.Path, "/api/") ||
			strings.HasPrefix(r.URL.Path, "/static/") || !strings.Contains(r.Header.Get("Accept"), "text/html") {
			next.ServeHTTP(w, r)
			return
		}
		ew := &errorPageWriter{ResponseWriter: w}
		next.ServeHTTP(ew, r)
		if !ew.intercept {
			return
		}
		s.renderErrorPage(w, r, ew.code, strings.TrimSpace(ew.buf.String()))
	})
}

func (s *Server) renderErrorPage(w http.ResponseWriter, r *http.Request, code int, msg string) {
	data := map[string]interface{}{"Title": http.StatusText(code), "Code": code, "Back": sameSiteReferer(r)}
	switch {
	case code == http.StatusNotFound:
		data["Heading"] = "That page isn’t here"
		data["Explain"] = "It may have been removed, or the link is out of date. A reply or task you followed may belong to another profile."
		if msg != "" && !strings.HasPrefix(msg, "404") {
			data["Explain"] = msg + "."
		}
	case code >= 500:
		data["Heading"] = "Something went wrong"
		data["Explain"] = "Expunge couldn’t show this page. Nothing was sent or changed. Try again, and if it keeps happening, check the terminal running delistd serve."
		data["Detail"] = msg
	default:
		data["Heading"] = http.StatusText(code)
		data["Explain"] = msg
	}
	h := w.Header()
	h.Del("Content-Length")
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	s.renderWithCSRF(w, r, "error.html", data)
}

// sameSiteReferer is the page the browser came from, as a path, when it is
// this app's own; "" otherwise.
func sameSiteReferer(r *http.Request) string {
	u, err := url.Parse(r.Referer())
	if err != nil || u.Host != r.Host || u.Path == "" || u.Path == r.URL.Path {
		return ""
	}
	if u.RawQuery != "" {
		return u.Path + "?" + u.RawQuery
	}
	return u.Path
}
