package main

import (
	"bytes"
	"errors"
	"os/exec"
)

// clipboardImagePNG reads the image on the macOS pasteboard as PNG bytes. It
// tries the PNG representation first and falls back to converting any image
// representation through NSImage. An empty result means the clipboard holds
// no image.
func clipboardImagePNG() ([]byte, error) {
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

// clipboardText reads plain text from the macOS pasteboard.
func clipboardText() string {
	out, err := exec.Command("pbpaste").Output()
	if err != nil {
		return ""
	}
	return string(out)
}
