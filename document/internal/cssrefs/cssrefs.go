// Package cssrefs lists the resource references in CSS text with a lexer, so a
// url() or @import inside a comment or string is never mistaken for one.
package cssrefs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	webparse "github.com/tdewolff/parse/v2"
	csslexer "github.com/tdewolff/parse/v2/css"
)

// References returns every url() and @import target in data, with CSS escapes
// decoded. It returns an error when the text is not valid UTF-8 or the lexer
// meets an invalid string, URL or escape. It performs no I/O.
func References(data []byte) ([]string, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("CSS is not valid UTF-8")
	}
	lexer := csslexer.NewLexer(webparse.NewInput(bytes.NewReader(data)))
	scanner := referenceScanner{lexer: lexer, references: make([]string, 0, 4)}
	for {
		tokenType, token := lexer.Next()
		if tokenType == csslexer.ErrorToken {
			if errors.Is(lexer.Err(), io.EOF) {
				return scanner.references, nil
			}
			return nil, fmt.Errorf("lex CSS: %w", lexer.Err())
		}
		if err := scanner.consume(tokenType, token); err != nil {
			return nil, err
		}
	}
}

type referenceScanner struct {
	lexer      *csslexer.Lexer
	references []string
	wantImport bool
}

func (s *referenceScanner) consume(tokenType csslexer.TokenType, token []byte) error {
	switch tokenType {
	case csslexer.BadStringToken, csslexer.BadURLToken:
		return errors.New("CSS contains an invalid string or URL")
	case csslexer.WhitespaceToken, csslexer.CommentToken:
		return nil
	case csslexer.AtKeywordToken:
		keyword, err := decodeCSSEscapes(token[1:])
		if err != nil {
			return err
		}
		s.wantImport = strings.EqualFold(keyword, "import")
		return nil
	case csslexer.URLToken:
		return s.appendReference(cssURLTokenReference(token))
	case csslexer.FunctionToken:
		return s.consumeFunction(token)
	case csslexer.StringToken:
		if s.wantImport {
			return s.appendReference(cssStringTokenValue(token))
		}
		s.wantImport = false
		return nil
	default:
		if s.wantImport {
			return errors.New("CSS import does not name a stylesheet")
		}
		return nil
	}
}

func (s *referenceScanner) consumeFunction(token []byte) error {
	name, err := decodeCSSEscapes(token[:len(token)-1])
	if err != nil {
		return err
	}
	isURL := strings.EqualFold(name, "url")
	if s.wantImport && !isURL {
		return errors.New("CSS import does not name a stylesheet")
	}
	s.wantImport = false
	if !isURL {
		return nil
	}
	return s.appendReference(cssURLFunctionReference(s.lexer))
}

func (s *referenceScanner) appendReference(reference string, err error) error {
	if err != nil {
		return err
	}
	s.references = append(s.references, reference)
	s.wantImport = false
	return nil
}

func cssURLTokenReference(token []byte) (string, error) {
	open := bytes.IndexByte(token, '(')
	if open < 0 || len(token) <= open+1 || token[len(token)-1] != ')' {
		return "", errors.New("CSS URL is incomplete")
	}
	value := bytes.TrimSpace(token[open+1 : len(token)-1])
	if len(value) != 0 && (value[0] == '\'' || value[0] == '"') {
		return cssStringTokenValue(value)
	}
	return decodeCSSEscapes(value)
}

func cssURLFunctionReference(lexer *csslexer.Lexer) (string, error) {
	var value []byte
	quoted := false
	for {
		tokenType, token := lexer.Next()
		switch tokenType {
		case csslexer.ErrorToken:
			return "", errors.New("CSS URL function is incomplete")
		case csslexer.BadStringToken, csslexer.BadURLToken:
			return "", errors.New("CSS URL function is invalid")
		case csslexer.CommentToken:
			continue
		case csslexer.WhitespaceToken:
			value = append(value, token...)
		case csslexer.RightParenthesisToken:
			value = bytes.TrimSpace(value)
			if quoted {
				return cssStringTokenValue(value)
			}
			if bytes.ContainsAny(value, " \t\r\n\f") {
				return "", errors.New("CSS URL contains unescaped whitespace")
			}
			return decodeCSSEscapes(value)
		case csslexer.StringToken:
			if len(bytes.TrimSpace(value)) != 0 {
				return "", errors.New("CSS URL has multiple values")
			}
			quoted = true
			value = append(value, token...)
		default:
			if quoted {
				return "", errors.New("CSS URL has content after its string")
			}
			value = append(value, token...)
		}
	}
}

func cssStringTokenValue(token []byte) (string, error) {
	if len(token) < 2 || token[len(token)-1] != token[0] || (token[0] != '\'' && token[0] != '"') {
		return "", errors.New("CSS string is incomplete")
	}
	return decodeCSSEscapes(token[1 : len(token)-1])
}

func decodeCSSEscapes(data []byte) (string, error) {
	var decoded strings.Builder
	decoded.Grow(len(data))
	for index := 0; index < len(data); {
		if data[index] != '\\' {
			decoded.WriteByte(data[index])
			index++
			continue
		}
		next, err := consumeCSSEscape(data, index+1, &decoded)
		if err != nil {
			return "", err
		}
		index = next
	}
	return decoded.String(), nil
}

func consumeCSSEscape(data []byte, index int, decoded *strings.Builder) (int, error) {
	if index == len(data) {
		return 0, errors.New("CSS escape is incomplete")
	}
	if isCSSNewline(data[index]) {
		return skipCSSLineBreak(data, index), nil
	}
	end := index
	for end < len(data) && end-index < 6 && isCSSHex(data[end]) {
		end++
	}
	if end == index {
		decoded.WriteByte(data[index])
		return index + 1, nil
	}
	character, err := parseCSSHexRune(data[index:end])
	if err != nil {
		return 0, err
	}
	decoded.WriteRune(character)
	if end < len(data) && isCSSWhitespace(data[end]) {
		end = skipCSSLineBreak(data, end)
	}
	return end, nil
}

func parseCSSHexRune(hexDigits []byte) (rune, error) {
	value, err := strconv.ParseUint(string(hexDigits), 16, 32)
	if err != nil {
		return 0, fmt.Errorf("decode CSS escape: %w", err)
	}
	if value > 0 && value <= unicode.MaxRune {
		candidate := rune(value) // #nosec G115 -- bounded above by unicode.MaxRune
		if utf8.ValidRune(candidate) {
			return candidate, nil
		}
	}
	return utf8.RuneError, nil
}

func skipCSSLineBreak(data []byte, index int) int {
	if data[index] == '\r' && index+1 < len(data) && data[index+1] == '\n' {
		return index + 2
	}
	return index + 1
}

func isCSSHex(value byte) bool {
	return value >= '0' && value <= '9' || value >= 'a' && value <= 'f' || value >= 'A' && value <= 'F'
}

func isCSSWhitespace(value byte) bool {
	return value == ' ' || value == '\t' || isCSSNewline(value)
}

func isCSSNewline(value byte) bool {
	return value == '\r' || value == '\n' || value == '\f'
}
