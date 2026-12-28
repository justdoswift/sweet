package main

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
)

// clipboardImagePNG reads the image on the macOS pasteboard as PNG bytes. It
// tries the PNG representation first and falls back to converting any image
// representation through NSImage. An empty result means the clipboard holds
// no image.
var clipboardImagePNG = func() ([]byte, error) {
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

// writeClipboard replaces the macOS pasteboard with text. Tests replace this
// variable so they never touch the user's real clipboard.
var writeClipboard = func(text string) error {
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// clipboardText reads plain text from the macOS pasteboard.
var clipboardText = func() string {
	out, err := exec.Command("pbpaste").Output()
	if err != nil {
		return ""
	}
	return string(out)
}
