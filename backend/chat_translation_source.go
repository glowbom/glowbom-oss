package main

import (
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Saved exports can be complete HTML without the doctype required of new model
// output. Check explicit document boundaries without repairing truncated HTML
// or changing the source used by the prompt, revision hash, and save conflict check.
func isCompleteTranslationSource(source string) bool {
	if len(source) > maxChatResultBytes || !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
		return false
	}
	source = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(source), "\ufeff"))
	tokens := html.NewTokenizer(strings.NewReader(source))
	started, closed, doctype := false, false, false
	for {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			return tokens.Err() == io.EOF && closed && len(tokens.Raw()) == 0
		}
		token := tokens.Token()
		switch kind {
		case html.DoctypeToken:
			fields := strings.Fields(token.Data)
			if started || doctype || len(fields) == 0 || !strings.EqualFold(fields[0], "html") {
				return false
			}
			doctype = true
		case html.StartTagToken, html.SelfClosingTagToken:
			if closed || (!started && (kind != html.StartTagToken || token.Data != "html")) || (started && token.Data == "html") {
				return false
			}
			started = true
		case html.EndTagToken:
			if !started || closed {
				return false
			}
			if token.Data == "html" {
				closed = true
			}
		case html.TextToken:
			if (!started || closed) && strings.TrimSpace(token.Data) != "" {
				return false
			}
		case html.CommentToken:
			// A tokenizer also returns unfinished comments at EOF. Those must
			// not make a truncated document look complete after its root closes.
			raw := string(tokens.Raw())
			if !strings.HasSuffix(raw, "-->") && !strings.HasSuffix(raw, "--!>") {
				return false
			}
		}
	}
}
