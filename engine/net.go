package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"

	"gotogay/webapi"
)

const maxBody = 64 << 20

// Network loads resources from the network, files and data URLs.
type Network struct {
	client *http.Client
	jar    *cookiejar.Jar
}

func NewNetwork() *Network {
	jar, _ := cookiejar.New(nil)
	return &Network{jar: jar, client: &http.Client{Jar: jar, Timeout: 60 * time.Second}}
}

const userAgent = "Mozilla/5.0 (" + runtime.GOOS + ") Gotogay/0.1"

// FileURL converts a file path to a URL.
func FileURL(name string) string {
	p, err := filepath.Abs(name)
	if err != nil {
		p = name
	}
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func filePath(u *url.URL) (string, error) {
	if u.Host != "" && u.Host != "localhost" {
		return "", errors.New("files on other computers are not accessible")
	}
	p := u.Path
	if runtime.GOOS == "windows" {
		p = strings.TrimPrefix(p, "/")
		if len(p) < 2 || p[1] != ':' || strings.HasPrefix(p, "/") {
			return "", fmt.Errorf("%s is not an absolute path", p)
		}
	}
	return filepath.FromSlash(p), nil
}

// allowed implements the access policy for subresources: web pages cannot
// read local files, and local pages only those below their own directory.
func allowed(page, target *url.URL) error {
	if target.Scheme != "file" {
		return nil
	}
	if page == nil {
		return nil // top-level navigation started by the user
	}
	if page.Scheme != "file" {
		return errors.New("web pages cannot access local files")
	}
	a, err := filePath(page)
	if err != nil {
		return err
	}
	b, err := filePath(target)
	if err != nil {
		return err
	}
	dir := filepath.Dir(a)
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	rel, err := filepath.Rel(dir, b)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("local pages can only access files below their own directory")
	}
	return nil
}

func dataURL(s string) (*webapi.Response, error) {
	meta, body, ok := strings.Cut(strings.TrimPrefix(s, "data:"), ",")
	if !ok {
		return nil, errors.New("malformed data URL")
	}
	raw, err := url.PathUnescape(body)
	if err != nil {
		raw = body
	}
	typ := meta
	if m, ok := strings.CutSuffix(meta, ";base64"); ok {
		typ = m
		raw = strings.TrimRight(strings.NewReplacer(" ", "", "\n", "", "\r", "", "\t", "", "-", "+", "_", "/").Replace(raw), "=")
		b, err := base64.RawStdEncoding.DecodeString(raw)
		if err != nil {
			return nil, err
		}
		raw = string(b)
	}
	if typ == "" {
		typ = "text/plain;charset=US-ASCII"
	}
	return &webapi.Response{URL: s, Status: 200, StatusText: "OK", Header: [][2]string{{"content-type", typ}}, Body: []byte(raw)}, nil
}

// Do performs a request. page is the URL of the requesting document, or nil
// for navigation.
func (n *Network) Do(ctx context.Context, r webapi.Request, page *url.URL) (*webapi.Response, error) {
	if strings.HasPrefix(r.URL, "data:") {
		return dataURL(r.URL)
	}
	u, err := url.Parse(r.URL)
	if err != nil {
		return nil, err
	}
	if err := allowed(page, u); err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "file":
		p, err := filePath(u)
		if err != nil {
			return nil, err
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if st, err := f.Stat(); err != nil || st.IsDir() {
			return nil, fmt.Errorf("%s is not a file", p)
		}
		b, err := readAll(f)
		if err != nil {
			return nil, err
		}
		return &webapi.Response{URL: r.URL, Status: 200, StatusText: "OK", Header: [][2]string{{"content-type", typeByName(p)}}, Body: b}, nil
	case "http", "https":
	default:
		return nil, fmt.Errorf("the URL scheme %q is not supported", u.Scheme)
	}
	if r.Method == "" {
		r.Method = "GET"
	}
	var body io.Reader
	if r.Body != nil {
		body = bytes.NewReader(r.Body)
	}
	u.Fragment = ""
	q, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		return nil, err
	}
	q.Header.Set("User-Agent", userAgent)
	q.Header.Set("Accept-Language", "en-US,en;q=0.9")
	for _, h := range r.Header {
		switch http.CanonicalHeaderKey(h[0]) {
		case "Host", "Cookie", "Content-Length", "Connection", "Origin", "Referer", "Accept-Encoding":
			continue // under the control of the engine
		}
		q.Header.Set(h[0], h[1])
	}
	if page != nil && (webapi.Origin(page) != webapi.Origin(u) || r.Method != "GET" && r.Method != "HEAD") {
		q.Header.Set("Origin", webapi.Origin(page))
	}
	c := *n.client
	if r.Anonymous {
		c.Jar = nil
	}
	redirected := false
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if r.NoRedirect {
			return http.ErrUseLastResponse
		}
		redirected = true
		if len(via) > 20 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("redirect to an unsupported scheme")
		}
		return nil
	}
	res, err := c.Do(q)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := readAll(res.Body)
	if err != nil {
		return nil, err
	}
	if r.NoRedirect && res.StatusCode >= 300 && res.StatusCode < 400 {
		b = nil
	}
	out := &webapi.Response{URL: res.Request.URL.String(), Status: res.StatusCode, StatusText: http.StatusText(res.StatusCode), Body: b, Redirected: redirected}
	for k, v := range res.Header {
		if k == "Set-Cookie" {
			continue
		}
		out.Header = append(out.Header, [2]string{strings.ToLower(k), strings.Join(v, ", ")})
	}
	return out, nil
}

func readAll(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxBody+1))
	if err == nil && len(b) > maxBody {
		err = errors.New("the resource is too large")
	}
	return b, err
}

func typeByName(p string) string {
	switch e := strings.ToLower(path.Ext(filepath.ToSlash(p))); e {
	case ".html", ".htm":
		return "text/html"
	case ".css":
		return "text/css"
	case ".js", ".mjs":
		return "text/javascript"
	case ".json":
		return "application/json"
	case ".txt", ".md", ".go":
		return "text/plain"
	default:
		if t := mime.TypeByExtension(e); t != "" {
			return t
		}
	}
	return "application/octet-stream"
}

func header(r *webapi.Response, name string) string {
	for _, h := range r.Header {
		if h[0] == name {
			return h[1]
		}
	}
	return ""
}

// decodeText converts a text resource to UTF-8 using its byte order mark, the
// Content-Type header or, for HTML, a <meta> declaration.
func decodeText(r *webapi.Response, isHTML bool) string {
	b := r.Body
	name := ""
	switch {
	case bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}):
		return webapi.Text(b[3:])
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		name = "utf-16be"
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		name = "utf-16le"
	default:
		if _, p, err := mime.ParseMediaType(header(r, "content-type")); err == nil {
			name = p["charset"]
		}
		if name == "" && isHTML {
			head := strings.ToLower(string(b[:min(len(b), 1024)]))
			if i := strings.Index(head, "charset="); i >= 0 {
				name = strings.TrimLeft(head[i+8:], `"' `)
				if j := strings.IndexAny(name, `"' />;`); j >= 0 {
					name = name[:j]
				}
			}
		}
		if name == "" && isHTML && !utf8.Valid(b) {
			name = "windows-1252"
		}
	}
	if n := strings.ToLower(name); n != "" && n != "utf-8" && n != "utf8" && n != "us-ascii" {
		if e, err := htmlindex.Get(n); err == nil {
			if s, err := e.NewDecoder().Bytes(b); err == nil {
				return webapi.Text(bytes.TrimPrefix(s, []byte("\ufeff")))
			}
		}
	}
	return webapi.Text(b)
}

// corsAllows checks whether a page may read a cross-origin response.
func corsAllows(page *url.URL, r *webapi.Response) bool {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme == "data" || u.Scheme == "file" { // files were checked by allowed
		return err == nil
	}
	if page != nil && webapi.Origin(page) == webapi.Origin(u) && webapi.Origin(u) != "null" {
		return true
	}
	a := strings.TrimSpace(header(r, "access-control-allow-origin"))
	return a == "*" || page != nil && a == webapi.Origin(page)
}
