package sr

import "github.com/a1s/sr/internal/fontres"

// RegisterTypeface registers a font file as faces of a typeface,
// for every build that begins later:
//
//	err := sr.RegisterTypeface("Corporate", "fonts/Corporate-Regular.ttf")
//	err = sr.RegisterTypeface("Corporate", "fonts/Corporate-Bold.ttf")
//
// A typeface that has a registered face is looked up among its registered
// faces only, and the host is not consulted for it. So a program that
// builds many documents spares each one the look at the host's fonts,
// and has the same faces on any machine.
//
// Each face in the file is registered under its own style bits,
// and replaces one registered for that style before. A relative path
// is taken from the working directory at the time of the call.
// The file is read here, and one that does not open as a font is an error.
//
// Strict mode refuses a typeface as before, registered or not.
// It is safe to call from many goroutines.
// See doc/template.md#registered-typefaces.
func RegisterTypeface(typeface, path string) error {
	return fontres.RegisterTypeface(typeface, path)
}

// ForgetTypefaces drops every typeface that RegisterTypeface registered,
// so that later builds look for them on the host.
func ForgetTypefaces() { fontres.ForgetTypefaces() }

// ForgetHostFonts makes the next build read every font file of the machine.
//
// The table of the machine's fonts is kept between builds. Each build
// that needs it checks the name, the size, and the times of every font file,
// and reads them all again where one differs. A program needs this call
// only where it rewrites a font file in place and keeps its size
// and its times. See doc/template.md#host-enumeration.
func ForgetHostFonts() { fontres.ForgetHostFonts() }

// ForgetOpenedFaces releases the memory of the font faces
// that are kept between builds.
//
// At most sixteen are kept, from at most 64 MB of font files.
// No build depends on the call, since a face is used again only
// for the same bytes. See doc/template.md#font-resolution.
func ForgetOpenedFaces() { fontres.ForgetOpenedFaces() }
