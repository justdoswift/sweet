module github.com/justdoswift/sweet/harness/goext

go 1.26

// PiG resolves this requirement to the version-matched staged SDK at build time.
require (
	github.com/Pi-in-Go/PiG/extensions/sdk v0.0.0
	github.com/evanw/esbuild v0.28.2
)

require golang.org/x/sys v0.0.0-20220715151400-c0bba94af5f8 // indirect
