package plugins

import (
	"assistente/internal/pluginpackage"
	"encoding/json"
	"golang.org/x/net/http/httpguts"
	"io/fs"
	"net"
	"net/url"
	"path"
	"strings"
)

// mcpTransport validates the transport-specific 1.0.0 shape before offering
// a component. A valid declaration may still require an unavailable runtime.
func mcpTransport(raw json.RawMessage, format string) (string, bool) {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return "", false
	}
	transport, _ := fields["type"].(string)
	switch transport {
	case "stdio":
		if command, _ := fields["command"].(string); !validExecutableToken(packageCommand(command, format)) {
			return "", false
		}
	case "sse", "streamable-http":
		endpoint, _ := fields["url"].(string)
		templated := format != "" && format != pluginpackage.AgentPlugins && strings.Contains(endpoint, "${")
		if !templated && !validMCPEndpoint(endpoint) {
			return "", false
		}
	default:
		return "", false
	}
	for key, value := range fields {
		switch key {
		case "type":
			continue
		case "timeout", "includeTools", "excludeTools":
			if format != pluginpackage.GeminiCLI {
				return "", false
			}
			if key == "timeout" {
				ms, ok := value.(float64)
				if !ok || ms < 0 {
					return "", false
				}
			} else {
				entries, ok := value.([]any)
				if !ok {
					return "", false
				}
				for _, v := range entries {
					if _, ok := v.(string); !ok {
						return "", false
					}
				}
			}
		case "url":
			if transport == "stdio" {
				return "", false
			}
		case "command":
			if transport != "stdio" {
				return "", false
			}
		case "args":
			args, ok := value.([]any)
			if transport != "stdio" || !ok {
				return "", false
			}
			for _, arg := range args {
				if _, ok := arg.(string); !ok {
					return "", false
				}
			}
		case "env", "headers":
			values, ok := value.(map[string]any)
			if !ok || (key == "env") != (transport == "stdio") {
				return "", false
			}
			seen := map[string]bool{}
			for name, v := range values {
				if key == "headers" {
					lower := strings.ToLower(name)
					headerValue, ok := v.(string)
					if !ok || !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(headerValue) || seen[lower] {
						return "", false
					}
					seen[lower] = true
				}
				if _, ok := v.(string); !ok || key == "env" && (name == "PLUGIN_ROOT" || name == "PLUGIN_DATA") {
					return "", false
				}
			}
		case "oauth":
			if format != pluginpackage.ClaudeCode || transport == "stdio" {
				return "", false
			}
			if _, ok := value.(map[string]any); !ok {
				return "", false
			}
		case "cwd":
			dir, ok := value.(string)
			if transport != "stdio" || !ok || !validWorkingDirectory(normalizePackageRoot(dir, format)) {
				return "", false
			}
		default:
			return "", false
		}
	}
	return transport, true
}

func validMCPEndpoint(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(address, "#") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback())
}

// Normalize only an entire root segment; a similarly named variable or prefix
// in a filename is literal. Discovery never consults the host environment.
func normalizePackageRoot(value, format string) string {
	root, rest, _ := strings.Cut(value, "/")
	if root == "${CLAUDE_PLUGIN_DATA}" && format == pluginpackage.ClaudeCode {
		if value == root {
			return "${PLUGIN_DATA}"
		}
		return "${PLUGIN_DATA}/" + rest
	}
	if root == "${CLAUDE_PLUGIN_ROOT}" && (format == pluginpackage.ClaudeCode || format == pluginpackage.Cursor) ||
		root == "${CURSOR_PLUGIN_ROOT}" && format == pluginpackage.Cursor {
		if value == root {
			return "${PLUGIN_ROOT}"
		}
		return "${PLUGIN_ROOT}/" + rest
	}
	return value
}

// Portable commands use ./ for bundled executables. Claude Code and Cursor
// also allow their platform variables in the command field.
func packageCommand(token, format string) string {
	value := normalizePackageRoot(token, format)
	if value != token && strings.HasPrefix(value, "${PLUGIN_ROOT}/") {
		return "./" + strings.TrimPrefix(value, "${PLUGIN_ROOT}/")
	}
	return token
}

func validExecutableToken(token string) bool {
	if token == "" || strings.ContainsAny(token, "\\:\x00\r\n") {
		return false
	}
	if path, ok := strings.CutPrefix(token, "./"); ok {
		return path != "." && fs.ValidPath(path)
	}
	return token != "." && token != ".." && !strings.ContainsAny(token, "/ \t")
}

func validWorkingDirectory(dir string) bool {
	for _, base := range []string{".", "${PLUGIN_ROOT}", "${PLUGIN_DATA}"} {
		if dir == base && base != "." {
			return true
		}
		rest, ok := strings.CutPrefix(dir, base+"/")
		if ok {
			clean := path.Clean(rest)
			return !strings.ContainsAny(rest, "\\:\x00") && !path.IsAbs(rest) && clean != ".." && !strings.HasPrefix(clean, "../")
		}
	}
	return false
}
