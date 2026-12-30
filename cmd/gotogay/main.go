// Command gotogay opens web pages in a native window or renders them to an
// image.
package main

import (
	"flag"
	"fmt"
	"image/png"
	"net/url"
	"os"
	"strings"
	"time"

	"gotogay/engine"
)

func main() {
	os.Exit(run())
}

func run() int {
	size := flag.String("size", "1024x768", "window size in CSS pixels, `WxH`")
	renderer := flag.String("renderer", "auto", "`backend`: auto, gpu or cpu")
	shot := flag.String("screenshot", "", "write a PNG `file` and exit; no window unless -renderer=gpu")
	full := flag.Bool("full", false, "with -screenshot: capture the whole page")
	scale := flag.Float64("scale", 1, "with -screenshot: device pixels per CSS pixel")
	delay := flag.Duration("delay", 100*time.Millisecond, "with -screenshot or -eval: time to wait after loading")
	eval := flag.String("eval", "", "run a `script` in the loaded page, print its result and exit")
	files := flag.Bool("allow-file-access", false, "let scripts of local pages read files below their directory with fetch()")
	quiet := flag.Bool("quiet", false, "do not print console messages")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: gotogay [flags] <file or URL>\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, "gotogay:", err)
		return 1
	}
	if flag.NArg() != 1 {
		flag.Usage()
		return 2
	}
	target, err := address(flag.Arg(0))
	if err != nil {
		return fail(err)
	}
	o := engine.Options{Title: "gotogay", AllowFiles: *files}
	if n, _ := fmt.Sscanf(*size, "%dx%d", &o.W, &o.H); n != 2 || o.W < 1 || o.H < 1 || o.W > 16384 || o.H > 16384 {
		return fail(fmt.Errorf("invalid size %q", *size))
	}
	switch *renderer {
	case "auto":
	case "gpu", "cpu":
		o.Renderer = *renderer
	default:
		return fail(fmt.Errorf("unknown renderer %q", *renderer))
	}
	batch := *shot != "" || *eval != ""
	o.Headless = batch && o.Renderer != "gpu"
	o.Scale = *scale
	v, err := engine.NewView(o)
	if err != nil {
		return fail(err)
	}
	v.OnLog = func(level, msg string) {
		if !*quiet {
			fmt.Fprintf(os.Stderr, "[%s] %s\n", level, msg)
		}
	}
	v.Open(target)
	if !batch {
		v.OnLog("info", "Renderer: "+v.Renderer())
		v.Run()
		return 0
	}
	defer v.Close()
	if err := v.Settle(*delay, 60*time.Second); err != nil {
		return fail(err)
	}
	if *eval != "" {
		s, err := v.Eval(*eval)
		if err != nil {
			return fail(err)
		}
		fmt.Println(s)
	}
	if *shot != "" {
		if *full {
			v.SetHeight(v.PageHeight())
		}
		f, err := os.Create(*shot)
		if err != nil {
			return fail(err)
		}
		if err := png.Encode(f, v.Screenshot()); err != nil {
			f.Close()
			return fail(err)
		}
		if err := f.Close(); err != nil {
			return fail(err)
		}
	}
	return 0
}

// address turns a command-line argument into a URL.
func address(s string) (string, error) {
	if _, err := os.Stat(s); err == nil {
		return engine.FileURL(s), nil
	}
	if u, err := url.Parse(s); err == nil && len(u.Scheme) > 1 {
		return s, nil
	}
	if host, _, _ := strings.Cut(s, "/"); strings.Contains(host, ".") || strings.HasPrefix(host, "localhost") {
		return "https://" + s, nil
	}
	return "", fmt.Errorf("%s: no such file", s)
}
