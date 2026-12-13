package builder

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxCompilerOptionsLength = 512
	maxCompilerOptionTokens  = 16
	maxBuildTagsCount        = 16

	allowedOuterOptionsHint = "-gcflags, -ldflags, -tags, -trimpath"
	allowedGCFlagsHint      = "-N, -l, -m, -m=1, -m=2"
	allowedLDFlagsHint      = "-s, -w"
)

type BuildOptions struct {
	CompilerOptions []string
}

type parsedCompilerOptions struct {
	hasGCFlags bool
	gcNoOpt    bool
	gcNoInline bool
	gcEscape   string

	hasLDFlags bool
	ldStripSym bool
	ldStripDwf bool

	hasTags bool
	tags    []string

	trimpath bool
}

func (p parsedCompilerOptions) canonicalArgs() []string {
	var args []string

	if p.hasGCFlags {
		var inner []string
		if p.gcNoOpt {
			inner = append(inner, "-N")
		}
		if p.gcNoInline {
			inner = append(inner, "-l")
		}
		if p.gcEscape != "" {
			inner = append(inner, p.gcEscape)
		}
		args = append(args, "-gcflags="+strings.Join(inner, " "))
	}

	if p.hasLDFlags {
		var inner []string
		if p.ldStripSym {
			inner = append(inner, "-s")
		}
		if p.ldStripDwf {
			inner = append(inner, "-w")
		}
		args = append(args, "-ldflags="+strings.Join(inner, " "))
	}

	if p.hasTags {
		sorted := make([]string, len(p.tags))
		copy(sorted, p.tags)
		sort.Strings(sorted)
		args = append(args, "-tags="+strings.Join(sorted, ","))
	}

	if p.trimpath {
		args = append(args, "-trimpath")
	}

	return args
}

// ParseCompilerOptions validates user-supplied Go compiler options against a strict
// allowlist and returns a canonical, deterministic list of arguments for go build/test.
func ParseCompilerOptions(raw string) ([]string, error) {
	if len(raw) > maxCompilerOptionsLength {
		return nil, fmt.Errorf("compiler options exceed maximum length of %d bytes", maxCompilerOptionsLength)
	}

	if !utf8.ValidString(raw) {
		return nil, fmt.Errorf("compiler options contain invalid UTF-8 sequence")
	}

	for _, r := range raw {
		if unicode.IsControl(r) && r != '\t' {
			return nil, fmt.Errorf("compiler options contain invalid control character")
		}
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}

	tokens, err := splitCommandLine(trimmed, maxCompilerOptionTokens)
	if err != nil {
		return nil, err
	}

	var parsed parsedCompilerOptions
	totalInnerTokens := 0

	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if token == "" || token == "--" || strings.HasPrefix(token, "@") || !strings.HasPrefix(token, "-") {
			return nil, fmt.Errorf(
				"unexpected compiler option argument %q (allowed: %s)",
				token,
				allowedOuterOptionsHint,
			)
		}

		name, value, hasValue := strings.Cut(token, "=")
		switch name {
		case "-trimpath":
			if hasValue {
				return nil, fmt.Errorf("compiler option %q does not accept a value", name)
			}
			if parsed.trimpath {
				return nil, fmt.Errorf("duplicate compiler option %q", name)
			}
			parsed.trimpath = true

		case "-gcflags":
			if parsed.hasGCFlags {
				return nil, fmt.Errorf("duplicate compiler option %q", name)
			}
			val, err := extractOptionValue(name, value, hasValue, tokens, &i)
			if err != nil {
				return nil, err
			}
			remaining := maxCompilerOptionTokens - len(tokens) - totalInnerTokens
			innerCount, err := parseGCFlags(val, &parsed, remaining)
			if err != nil {
				return nil, err
			}
			totalInnerTokens += innerCount
			parsed.hasGCFlags = true

		case "-ldflags":
			if parsed.hasLDFlags {
				return nil, fmt.Errorf("duplicate compiler option %q", name)
			}
			val, err := extractOptionValue(name, value, hasValue, tokens, &i)
			if err != nil {
				return nil, err
			}
			remaining := maxCompilerOptionTokens - len(tokens) - totalInnerTokens
			innerCount, err := parseLDFlags(val, &parsed, remaining)
			if err != nil {
				return nil, err
			}
			totalInnerTokens += innerCount
			parsed.hasLDFlags = true

		case "-tags":
			if parsed.hasTags {
				return nil, fmt.Errorf("duplicate compiler option %q", name)
			}
			val, err := extractOptionValue(name, value, hasValue, tokens, &i)
			if err != nil {
				return nil, err
			}
			tags, err := parseBuildTags(val)
			if err != nil {
				return nil, err
			}
			parsed.tags = tags
			parsed.hasTags = true

		default:
			return nil, fmt.Errorf(
				"unsupported compiler option %q (allowed: %s)",
				name,
				allowedOuterOptionsHint,
			)
		}

		if len(tokens)+totalInnerTokens > maxCompilerOptionTokens {
			return nil, fmt.Errorf("too many tokens in compiler options (max %d)", maxCompilerOptionTokens)
		}
	}

	return parsed.canonicalArgs(), nil
}

func extractOptionValue(name, inlineValue string, hasInline bool, tokens []string, idx *int) (string, error) {
	if hasInline {
		if strings.TrimSpace(inlineValue) == "" {
			return "", fmt.Errorf("compiler option %q requires a value", name)
		}
		return inlineValue, nil
	}

	if *idx+1 >= len(tokens) {
		return "", fmt.Errorf("compiler option %q requires a value", name)
	}

	*idx++
	val := tokens[*idx]
	if strings.TrimSpace(val) == "" {
		return "", fmt.Errorf("compiler option %q requires a value", name)
	}

	return val, nil
}

func parseGCFlags(val string, out *parsedCompilerOptions, maxTokens int) (int, error) {
	fields := strings.Fields(val)
	if len(fields) == 0 {
		return 0, fmt.Errorf("compiler option \"-gcflags\" requires a value")
	}
	if len(fields) > maxTokens {
		return 0, fmt.Errorf("too many tokens in compiler options (max %d)", maxCompilerOptionTokens)
	}

	for _, tok := range fields {
		if !strings.HasPrefix(tok, "-") && strings.Contains(tok, "=") {
			return 0, fmt.Errorf(
				"package patterns are not supported in -gcflags (%q); allowed flags: %s",
				tok,
				allowedGCFlagsHint,
			)
		}

		switch tok {
		case "-N":
			if out.gcNoOpt {
				return 0, fmt.Errorf("duplicate -gcflags option %q", tok)
			}
			out.gcNoOpt = true
		case "-l":
			if out.gcNoInline {
				return 0, fmt.Errorf("duplicate -gcflags option %q", tok)
			}
			out.gcNoInline = true
		case "-m", "-m=1":
			if out.gcEscape != "" {
				return 0, fmt.Errorf("duplicate or conflicting -gcflags option %q (escape analysis level already set)", tok)
			}
			out.gcEscape = "-m"
		case "-m=2":
			if out.gcEscape != "" {
				return 0, fmt.Errorf("duplicate or conflicting -gcflags option %q (escape analysis level already set)", tok)
			}
			out.gcEscape = "-m=2"
		default:
			return 0, fmt.Errorf("unsupported -gcflags option %q (allowed: %s)", tok, allowedGCFlagsHint)
		}
	}

	return len(fields), nil
}

func parseLDFlags(val string, out *parsedCompilerOptions, maxTokens int) (int, error) {
	fields := strings.Fields(val)
	if len(fields) == 0 {
		return 0, fmt.Errorf("compiler option \"-ldflags\" requires a value")
	}
	if len(fields) > maxTokens {
		return 0, fmt.Errorf("too many tokens in compiler options (max %d)", maxCompilerOptionTokens)
	}

	for _, tok := range fields {
		if !strings.HasPrefix(tok, "-") && strings.Contains(tok, "=") {
			return 0, fmt.Errorf(
				"package patterns are not supported in -ldflags (%q); allowed flags: %s",
				tok,
				allowedLDFlagsHint,
			)
		}

		switch tok {
		case "-s":
			if out.ldStripSym {
				return 0, fmt.Errorf("duplicate -ldflags option %q", tok)
			}
			out.ldStripSym = true
		case "-w":
			if out.ldStripDwf {
				return 0, fmt.Errorf("duplicate -ldflags option %q", tok)
			}
			out.ldStripDwf = true
		default:
			return 0, fmt.Errorf("unsupported -ldflags option %q (allowed: %s)", tok, allowedLDFlagsHint)
		}
	}

	return len(fields), nil
}

func parseBuildTags(val string) ([]string, error) {
	parts := strings.Split(val, ",")
	if len(parts) > maxBuildTagsCount {
		return nil, fmt.Errorf("too many build tags in -tags (max %d)", maxBuildTagsCount)
	}

	seen := make(map[string]struct{}, len(parts))
	tags := make([]string, 0, len(parts))
	for _, tag := range parts {
		if tag == "" {
			return nil, fmt.Errorf("empty build tag in -tags")
		}
		if !isValidBuildTag(tag) {
			return nil, fmt.Errorf("invalid build tag %q in -tags (allowed characters: letters, digits, '_', '.')", tag)
		}
		if _, dup := seen[tag]; dup {
			return nil, fmt.Errorf("duplicate build tag %q in -tags", tag)
		}
		seen[tag] = struct{}{}
		tags = append(tags, tag)
	}

	return tags, nil
}

func isValidBuildTag(tag string) bool {
	if len(tag) == 0 {
		return false
	}

	for i := 0; i < len(tag); i++ {
		c := tag[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isLetter && !isDigit && c != '_' && c != '.' {
			return false
		}
	}

	return true
}

func splitCommandLine(input string, maxTokens int) ([]string, error) {
	var (
		out      []string
		current  strings.Builder
		quote    rune
		escaped  bool
		hasToken bool
	)

	flush := func() error {
		if !hasToken {
			return nil
		}

		if len(out) >= maxTokens {
			return fmt.Errorf("too many tokens in compiler options (max %d)", maxTokens)
		}

		out = append(out, current.String())
		current.Reset()
		hasToken = false
		return nil
	}

	for _, ch := range input {
		switch {
		case escaped:
			current.WriteRune(ch)
			hasToken = true
			escaped = false
		case ch == '\\' && quote != '\'':
			escaped = true
			hasToken = true
		case quote != 0:
			if ch == quote {
				quote = 0
				continue
			}

			current.WriteRune(ch)
			hasToken = true
		case ch == '\'' || ch == '"':
			quote = ch
			hasToken = true
		case ch == ' ' || ch == '\t':
			if err := flush(); err != nil {
				return nil, err
			}
		default:
			current.WriteRune(ch)
			hasToken = true
		}
	}

	if escaped {
		return nil, fmt.Errorf("unterminated escape sequence in compiler options")
	}

	if quote != 0 {
		return nil, fmt.Errorf("unterminated quoted string in compiler options")
	}

	if err := flush(); err != nil {
		return nil, err
	}

	return out, nil
}
