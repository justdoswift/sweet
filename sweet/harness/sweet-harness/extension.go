// Package sweetharness is the native Go harness for Sweet: one PiG extension
// replacing the TypeScript extensions in sweet/harness/extensions.
package sweetharness

import (
	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

const harnessVersion = "0.0.3"

// Extension returns the Sweet harness extension for PiG.
func Extension() *sdk.Extension {
	e := sdk.New("sweet-harness")
	registerIdentity(e)
	registerPromptSections(e)
	registerProgressEvents(e)
	registerStreamRetry(e)
	registerDeepSeek(e)
	registerCodemode(e)
	registerTools(e)
	registerSweetTools(e)
	registerSessionTree(e)
	e.Command("harness", "Show the sweet harness version", func(ctx sdk.Context, _ string) error {
		ctx.Notify("sweet harness "+harnessVersion, "info")
		return nil
	})
	return e
}
