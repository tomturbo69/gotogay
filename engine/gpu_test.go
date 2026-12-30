package engine

import (
	"image"
	"os"
	"testing"
	"time"
)

// TestGPU compares both renderers. It opens a window, so it only runs when
// GOTOGAY_GPU_TEST is set.
func TestGPU(t *testing.T) {
	if os.Getenv("GOTOGAY_GPU_TEST") == "" {
		t.Skip("GOTOGAY_GPU_TEST is not set")
	}
	shot := func(o Options) *image.RGBA {
		o.W, o.H, o.Scale = 1000, 860, 1
		v, err := NewView(o)
		if err != nil {
			t.Fatal(err)
		}
		defer v.Close()
		v.Open(FileURL("../examples/showcase.html"))
		if err := v.Settle(0, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if _, err := v.Eval("document.getElementById('anim').style.animation = 'none'"); err != nil {
			t.Fatal(err)
		}
		return v.Screenshot()
	}
	gpu, cpu := shot(Options{Renderer: "gpu"}), shot(Options{Headless: true})
	if gpu.Rect != cpu.Rect {
		t.Skipf("the window has another size: %v", gpu.Rect)
	}
	bad := 0
	for i := range gpu.Pix {
		if d := int(gpu.Pix[i]) - int(cpu.Pix[i]); d > 8 || d < -8 {
			bad++
		}
	}
	// Ties on the diagonal between two border colours may differ.
	if bad > 200 {
		t.Errorf("%d colour values differ", bad)
	}
}
