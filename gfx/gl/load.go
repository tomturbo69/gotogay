package gl

import (
	"fmt"
	"reflect"
	"unsafe"
)

func load(f *funcs, proc func(string) uintptr) error {
	v := reflect.ValueOf(f).Elem()
	for i := range v.NumField() {
		name := "gl" + v.Type().Field(i).Name
		p := proc(name)
		if p == 0 {
			return fmt.Errorf("%s is not available", name)
		}
		*(*uintptr)(v.Field(i).Addr().UnsafePointer()) = p
	}
	return nil
}

// str copies a C string returned by OpenGL.
func str(p uintptr) string {
	if p == 0 {
		return ""
	}
	base := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	n := 0
	for n < 256 && *(*byte)(unsafe.Add(base, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(base), n))
}
