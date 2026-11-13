package logexport

import (
	"encoding/json"
	"github.com/multica-ai/multica/server/pkg/redact"
	"sort"
	"strings"
)

// Marshal masks every string, including metadata and JSON keys. Values from
// stored custom environments cover secrets without recognizable token shapes.
func Marshal(value any, environments []map[string]string) ([]byte, error) {
	var literals []string
	for _, env := range environments {
		for name, value := range env {
			name = strings.ToUpper(name)
			secret := false
			for _, fragment := range []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "PASSPHRASE", "API_KEY", "APIKEY", "CREDENTIAL", "COOKIE", "PRIVATE_KEY", "AUTHORIZATION", "DATABASE_URL", "DSN", "ACCESS_KEY", "WEBHOOK"} {
				if strings.Contains(name, fragment) {
					secret = true
					break
				}
			}
			if secret && value != "" {
				literals = append(literals, value)
			}
		}
	}
	sort.Slice(literals, func(i, j int) bool { return len(literals[i]) > len(literals[j]) })
	mask := func(value string) string {
		for _, literal := range literals {
			value = strings.ReplaceAll(value, literal, "[REDACTED ENV VALUE]")
		}
		return redact.Text(value)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var decoded any
	if err = json.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	var walk func(any, int) any
	walk = func(v any, depth int) any {
		if depth >= 32 {
			return "[REDACTED DEPTH LIMIT]"
		}
		switch item := v.(type) {
		case string:
			return mask(item)
		case map[string]any:
			out := make(map[string]any, len(item))
			for k, v := range item {
				switch strings.ToLower(strings.ReplaceAll(k, "-", "_")) {
				case "token", "access_token", "refresh_token", "api_key", "apikey", "password", "secret", "client_secret", "authorization", "private_key":
					out[mask(k)] = "[REDACTED CREDENTIAL]"
				default:
					out[mask(k)] = walk(v, depth+1)
				}
			}
			return out
		case []any:
			out := make([]any, len(item))
			for i, v := range item {
				out[i] = walk(v, depth+1)
			}
			return out
		default:
			return v
		}
	}
	result, err := json.MarshalIndent(walk(decoded, 0), "", "  ")
	return append(result, '\n'), err
}
