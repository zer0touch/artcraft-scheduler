package mcpconfig

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type tomlBlock struct {
	isHeader bool
	keys     []string
	isArray  bool
	lines    []string
	command  string
}

func mergeCodexTOML(existing []byte, managed map[string]ServerConfig, opts MergeOptions) ([]byte, error) {
	trimmed := strings.TrimSpace(string(existing))

	var blocks []tomlBlock
	if trimmed != "" {
		var err error
		blocks, err = parseTOMLBlocks(string(existing))
		if err != nil {
			return nil, err
		}
	}

	serverCommands := make(map[string]string)
	for _, b := range blocks {
		if b.isHeader && !b.isArray && len(b.keys) == 2 && b.keys[0] == "mcp_servers" {
			if b.command != "" {
				serverCommands[b.keys[1]] = b.command
			} else if _, exists := serverCommands[b.keys[1]]; !exists {
				serverCommands[b.keys[1]] = ""
			}
		}
	}

	prevSet := make(map[string]struct{}, len(opts.PreviousManaged))
	for _, name := range opts.PreviousManaged {
		prevSet[name] = struct{}{}
	}

	dropServers := make(map[string]bool, len(managed)+len(prevSet))
	for name := range managed {
		dropServers[name] = true
	}
	for name := range prevSet {
		dropServers[name] = true
	}
	if opts.IsArtCraft != nil {
		for _, b := range blocks {
			if b.isHeader && !b.isArray && len(b.keys) >= 2 && b.keys[0] == "mcp_servers" {
				name := b.keys[1]
				if !dropServers[name] && opts.IsArtCraft(name, serverCommands[name]) {
					dropServers[name] = true
				}
			}
		}
	}

	isDropped := func(b tomlBlock) bool {
		return b.isHeader && !b.isArray && len(b.keys) >= 2 && b.keys[0] == "mcp_servers" && dropServers[b.keys[1]]
	}

	var keptLines []string
	for i, b := range blocks {
		if !isDropped(b) {
			keptLines = append(keptLines, b.lines...)
			continue
		}
		if i+1 < len(blocks) && !isDropped(blocks[i+1]) {
			if trailing := extractTrailingHeaderComments(b.lines); len(trailing) > 0 {
				keptLines = appendPreservingSingleBlankSeparator(keptLines, trailing)
			}
		}
	}

	// Trim trailing blank lines from keptLines before appending managed servers or finalizing.
	for len(keptLines) > 0 && strings.TrimSpace(keptLines[len(keptLines)-1]) == "" {
		keptLines = keptLines[:len(keptLines)-1]
	}

	var outLines []string
	outLines = append(outLines, keptLines...)

	if len(managed) > 0 {
		names := make([]string, 0, len(managed))
		for name := range managed {
			names = append(names, name)
		}
		sort.Strings(names)

		for _, name := range names {
			if len(outLines) > 0 {
				outLines = append(outLines, "")
			}
			outLines = append(outLines, formatTOMLServerBlock(name, managed[name])...)
		}
	}

	if len(outLines) == 0 {
		return []byte{}, nil
	}
	return []byte(strings.Join(outLines, "\n") + "\n"), nil
}

func appendPreservingSingleBlankSeparator(existing, addition []string) []string {
	start := 0
	for start < len(addition) && strings.TrimSpace(addition[start]) == "" {
		start++
	}
	if start >= len(addition) {
		return existing
	}
	if len(existing) > 0 && strings.TrimSpace(existing[len(existing)-1]) != "" {
		existing = append(existing, "")
	}
	return append(existing, addition[start:]...)
}

func extractTrailingHeaderComments(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	lastContent := 0
	for i := len(lines) - 1; i >= 1; i-- {
		t := strings.TrimSpace(lines[i])
		if t != "" && !strings.HasPrefix(t, "#") {
			lastContent = i
			break
		}
	}
	tail := lines[lastContent+1:]
	blankIdx := -1
	for i, l := range tail {
		if strings.TrimSpace(l) == "" {
			blankIdx = i
			break
		}
	}
	if blankIdx == -1 {
		return nil
	}
	for _, l := range tail[blankIdx+1:] {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			return tail[blankIdx:]
		}
	}
	return nil
}

func parseTOMLBlocks(input string) ([]tomlBlock, error) {
	input = strings.ReplaceAll(input, "\r\n", "\n")
	if strings.HasSuffix(input, "\n") {
		input = input[:len(input)-1]
	}
	rawLines := strings.Split(input, "\n")

	blocks := []tomlBlock{{isHeader: false}}
	multilineDelim := ""
	bracketDepth := 0

	for _, line := range rawLines {
		if multilineDelim == "" && bracketDepth == 0 {
			trimmed := strings.TrimLeft(line, " \t")
			if strings.HasPrefix(trimmed, "[") {
				keys, isArray, ok := parseTOMLSectionHeader(trimmed)
				if !ok {
					return nil, fmt.Errorf("mcpconfig: invalid TOML section header %q", trimmed)
				}
				blocks = append(blocks, tomlBlock{
					isHeader: true,
					keys:     keys,
					isArray:  isArray,
					lines:    []string{line},
				})
				continue
			}

			cur := &blocks[len(blocks)-1]
			if cur.isHeader && !cur.isArray && len(cur.keys) == 2 && cur.keys[0] == "mcp_servers" {
				if k, v, ok := parseTOMLKeyStringValue(line); ok && k == "command" {
					cur.command = v
				}
			}
		}

		cur := &blocks[len(blocks)-1]
		cur.lines = append(cur.lines, line)
		multilineDelim, bracketDepth = scanTOMLContentLine(line, multilineDelim, bracketDepth)
	}

	if len(blocks) > 0 && !blocks[0].isHeader && len(blocks[0].lines) == 0 {
		blocks = blocks[1:]
	}
	return blocks, nil
}

func scanTOMLContentLine(line string, multilineDelim string, bracketDepth int) (string, int) {
	i := 0
	for i < len(line) {
		if multilineDelim != "" {
			if multilineDelim == `"""` {
				if line[i] == '\\' {
					i += 2
					continue
				}
				if strings.HasPrefix(line[i:], `"""`) {
					i += 3
					for extra := 0; extra < 2 && i < len(line) && line[i] == '"'; extra++ {
						i++
					}
					multilineDelim = ""
					continue
				}
				i++
				continue
			}

			// Multiline literal string '''...''' (no escapes)
			if strings.HasPrefix(line[i:], `'''`) {
				i += 3
				for extra := 0; extra < 2 && i < len(line) && line[i] == '\''; extra++ {
					i++
				}
				multilineDelim = ""
				continue
			}
			i++
			continue
		}

		switch line[i] {
		case '#':
			return multilineDelim, bracketDepth
		case '"':
			if strings.HasPrefix(line[i:], `"""`) {
				multilineDelim = `"""`
				i += 3
				continue
			}
			i++
			for i < len(line) {
				if line[i] == '\\' {
					i += 2
					continue
				}
				if line[i] == '"' {
					i++
					break
				}
				i++
			}
		case '\'':
			if strings.HasPrefix(line[i:], `'''`) {
				multilineDelim = `'''`
				i += 3
				continue
			}
			i++
			for i < len(line) {
				if line[i] == '\'' {
					i++
					break
				}
				i++
			}
		case '[':
			bracketDepth++
			i++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
			i++
		default:
			i++
		}
	}
	return multilineDelim, bracketDepth
}

func parseTOMLSectionHeader(trimmed string) ([]string, bool, bool) {
	if !strings.HasPrefix(trimmed, "[") {
		return nil, false, false
	}
	isArray := false
	pos := 1
	if strings.HasPrefix(trimmed, "[[") {
		isArray = true
		pos = 2
	}

	var keys []string
	for {
		pos = skipTOMLWhitespace(trimmed, pos)
		key, nextPos, ok := parseTOMLKey(trimmed, pos)
		if !ok {
			return nil, false, false
		}
		keys = append(keys, key)
		pos = skipTOMLWhitespace(trimmed, nextPos)
		if pos < len(trimmed) && trimmed[pos] == '.' {
			pos++
			continue
		}
		break
	}

	if isArray {
		if !strings.HasPrefix(trimmed[pos:], "]]") {
			return nil, false, false
		}
		pos += 2
	} else {
		if pos >= len(trimmed) || trimmed[pos] != ']' {
			return nil, false, false
		}
		pos++
	}

	pos = skipTOMLWhitespace(trimmed, pos)
	if pos < len(trimmed) && trimmed[pos] != '#' {
		return nil, false, false
	}
	return keys, isArray, len(keys) > 0
}

func parseTOMLKeyStringValue(line string) (string, string, bool) {
	pos := skipTOMLWhitespace(line, 0)
	if pos >= len(line) || line[pos] == '#' {
		return "", "", false
	}
	key, pos, ok := parseTOMLKey(line, pos)
	if !ok {
		return "", "", false
	}
	pos = skipTOMLWhitespace(line, pos)
	if pos >= len(line) || line[pos] != '=' {
		return "", "", false
	}
	pos = skipTOMLWhitespace(line, pos+1)
	if pos >= len(line) {
		return "", "", false
	}

	var val string
	switch line[pos] {
	case '"':
		if strings.HasPrefix(line[pos:], `"""`) {
			return "", "", false
		}
		val, pos, ok = parseTOMLBasicString(line, pos)
	case '\'':
		if strings.HasPrefix(line[pos:], `'''`) {
			return "", "", false
		}
		val, pos, ok = parseTOMLLiteralString(line, pos)
	default:
		return "", "", false
	}
	if !ok {
		return "", "", false
	}
	pos = skipTOMLWhitespace(line, pos)
	if pos < len(line) && line[pos] != '#' {
		return "", "", false
	}
	return key, val, true
}

func parseTOMLKey(s string, pos int) (string, int, bool) {
	if pos >= len(s) {
		return "", pos, false
	}
	switch s[pos] {
	case '"':
		return parseTOMLBasicString(s, pos)
	case '\'':
		return parseTOMLLiteralString(s, pos)
	default:
		start := pos
		for pos < len(s) && isTOMLBareKeyByte(s[pos]) {
			pos++
		}
		if pos == start {
			return "", pos, false
		}
		return s[start:pos], pos, true
	}
}

func parseTOMLBasicString(s string, pos int) (string, int, bool) {
	if pos >= len(s) || s[pos] != '"' {
		return "", pos, false
	}
	pos++
	var b strings.Builder
	for pos < len(s) {
		c := s[pos]
		if c == '"' {
			return b.String(), pos + 1, true
		}
		if c == '\\' {
			pos++
			if pos >= len(s) {
				return "", pos, false
			}
			switch s[pos] {
			case 'b':
				b.WriteByte('\b')
				pos++
			case 't':
				b.WriteByte('\t')
				pos++
			case 'n':
				b.WriteByte('\n')
				pos++
			case 'f':
				b.WriteByte('\f')
				pos++
			case 'r':
				b.WriteByte('\r')
				pos++
			case '"':
				b.WriteByte('"')
				pos++
			case '\\':
				b.WriteByte('\\')
				pos++
			case 'u':
				if pos+5 > len(s) {
					return "", pos, false
				}
				v, err := strconv.ParseUint(s[pos+1:pos+5], 16, 32)
				if err != nil {
					return "", pos, false
				}
				b.WriteRune(rune(v))
				pos += 5
			case 'U':
				if pos+9 > len(s) {
					return "", pos, false
				}
				v, err := strconv.ParseUint(s[pos+1:pos+9], 16, 32)
				if err != nil || !utf8.ValidRune(rune(v)) {
					return "", pos, false
				}
				b.WriteRune(rune(v))
				pos += 9
			default:
				return "", pos, false
			}
			continue
		}
		b.WriteByte(c)
		pos++
	}
	return "", pos, false
}

func parseTOMLLiteralString(s string, pos int) (string, int, bool) {
	if pos >= len(s) || s[pos] != '\'' {
		return "", pos, false
	}
	pos++
	start := pos
	for pos < len(s) {
		if s[pos] == '\'' {
			return s[start:pos], pos + 1, true
		}
		pos++
	}
	return "", pos, false
}

func skipTOMLWhitespace(s string, pos int) int {
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
		pos++
	}
	return pos
}

func isTOMLBareKeyByte(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '_' || c == '-'
}

func formatTOMLKey(k string) string {
	if k != "" {
		bare := true
		for i := 0; i < len(k); i++ {
			if !isTOMLBareKeyByte(k[i]) {
				bare = false
				break
			}
		}
		if bare {
			return k
		}
	}
	return formatTOMLString(k)
}

func formatTOMLString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func formatTOMLServerBlock(name string, cfg ServerConfig) []string {
	key := formatTOMLKey(name)
	lines := []string{
		fmt.Sprintf("[mcp_servers.%s]", key),
		fmt.Sprintf("command = %s", formatTOMLString(cfg.Command)),
	}
	if len(cfg.Args) > 0 {
		quotedArgs := make([]string, len(cfg.Args))
		for i, arg := range cfg.Args {
			quotedArgs[i] = formatTOMLString(arg)
		}
		lines = append(lines, fmt.Sprintf("args = [%s]", strings.Join(quotedArgs, ", ")))
	}
	if len(cfg.Env) > 0 {
		lines = append(lines, "")
		lines = append(lines, fmt.Sprintf("[mcp_servers.%s.env]", key))
		envKeys := make([]string, 0, len(cfg.Env))
		for k := range cfg.Env {
			envKeys = append(envKeys, k)
		}
		sort.Strings(envKeys)
		for _, k := range envKeys {
			lines = append(lines, fmt.Sprintf("%s = %s", formatTOMLKey(k), formatTOMLString(cfg.Env[k])))
		}
	}
	return lines
}
