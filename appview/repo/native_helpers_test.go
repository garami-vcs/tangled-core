package repo

import (
	"reflect"
	"testing"

	"tangled.org/core/appview/pages"
)

func TestNativeBreadCrumbs(t *testing.T) {
	got := nativeBreadCrumbs("owner.example/native", "release/1", "src/lib/main.go")
	want := []pages.NativeBreadCrumb{
		{
			Name: "owner.example/native",
			URL:  "/owner.example/native/tree/release%2F1",
		},
		{
			Name: "src",
			URL:  "/owner.example/native/tree/release%2F1/src",
		},
		{
			Name: "lib",
			URL:  "/owner.example/native/tree/release%2F1/src%2Flib",
		},
		{
			Name: "main.go",
			URL:  "/owner.example/native/tree/release%2F1/src%2Flib%2Fmain.go",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nativeBreadCrumbs() = %#v, want %#v", got, want)
	}
}
