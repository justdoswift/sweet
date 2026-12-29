package main

import (
	"bytes"
	"errors"
	"os/exec"
	"runtime"
	"strings"
)

// clipboardImagePNG reads the image on the system clipboard as PNG bytes. On
// macOS it tries the PNG pasteboard representation first and falls back to
// converting any image representation through NSImage; on Linux it asks
// wl-paste or xclip for image/png. An empty result means the clipboard holds
// no image.
var clipboardImagePNG = func() ([]byte, error) {
	if runtime.GOOS == "linux" {
		return linuxClipboardImagePNG()
	}
	const script = `import AppKit; let p = NSPasteboard.general; if let d = p.data(forType: .png) { FileHandle.standardOutput.write(d) } else if let im = p.readObjects(forClasses: [NSImage.self], options: nil)?.first as? NSImage, let ti = im.tiffRepresentation, let r = NSBitmapImageRep(data: ti), let png = r.representation(using: .png, properties: [:]) { FileHandle.standardOutput.write(png) }`
	out, err := exec.Command("swift", "-e", script).Output()
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("no image on the clipboard")
	}
	return bytes.Clone(out), nil
}

// writeClipboard replaces the system clipboard with text. Tests replace this
// variable so they never touch the user's real clipboard.
var writeClipboard = func(text string) error {
	if runtime.GOOS == "linux" {
		return runClipboardWriter(text,
			[]string{"wl-copy"},
			[]string{"xclip", "-selection", "clipboard"},
			[]string{"xsel", "--clipboard", "--input"},
		)
	}
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// clipboardText reads plain text from the system clipboard.
var clipboardText = func() string {
	if runtime.GOOS == "linux" {
		for _, argv := range [][]string{
			{"wl-paste", "--no-newline"},
			{"xclip", "-selection", "clipboard", "-o"},
			{"xsel", "--clipboard", "--output"},
		} {
			if out, err := exec.Command(argv[0], argv[1:]...).Output(); err == nil {
				return string(out)
			}
		}
		return ""
	}
	out, err := exec.Command("pbpaste").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// runClipboardWriter feeds text to the first clipboard tool installed.
func runClipboardWriter(text string, candidates ...[]string) error {
	var missing error
	for _, argv := range candidates {
		if _, err := exec.LookPath(argv[0]); err != nil {
			if missing == nil {
				missing = err
			}
			continue
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	}
	if missing == nil {
		missing = errors.New("no clipboard tool found")
	}
	return missing
}

// linuxClipboardImagePNG asks Wayland or X11 clipboard tools for a PNG image.
func linuxClipboardImagePNG() ([]byte, error) {
	for _, argv := range [][]string{
		{"wl-paste", "--type", "image/png"},
		{"xclip", "-selection", "clipboard", "-t", "image/png", "-o"},
	} {
		if _, err := exec.LookPath(argv[0]); err != nil {
			continue
		}
		out, err := exec.Command(argv[0], argv[1:]...).Output()
		if err == nil && len(out) > 0 {
			return bytes.Clone(out), nil
		}
	}
	return nil, errors.New("no image on the clipboard")
}
