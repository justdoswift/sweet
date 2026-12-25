package sweetharness

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	sdk "github.com/Pi-in-Go/PiG/extensions/sdk"
)

// sweetUserAgent tells provider gateways and logs that requests come from
// Sweet, not Pi.
func sweetUserAgent() string {
	v := strings.TrimSpace(os.Getenv("SWEET_VERSION"))
	if v == "" {
		v = "dev"
	}
	parts := []string{runtime.GOOS}
	if rv := runtime.Version(); rv != "" {
		parts = append(parts, rv)
	}
	parts = append(parts, runtime.GOARCH)
	return fmt.Sprintf("Sweet/%s (%s)", v, strings.Join(parts, "; "))
}

func registerIdentity(e *sdk.Extension) {
	e.OnEvent(sdk.EventBeforeProviderHeaders, func(_ sdk.Context, data map[string]any) (any, error) {
		headers, ok := data["headers"].(map[string]any)
		if !ok {
			return nil, nil
		}
		for k := range headers {
			if strings.EqualFold(k, "user-agent") {
				delete(headers, k)
			}
		}
		headers["User-Agent"] = sweetUserAgent()
		return nil, nil
	})
}
