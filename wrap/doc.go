// Package wrap provides null-safe wrappers over github.com/go-telegram/bot/models.
//
// Usage:
//
//	text := wrap.Update(update).GetMessage().GetText()
//
// Instead of:
//
//	if update != nil && update.Message != nil {
//	    text = update.Message.Text
//	}
//
//go:generate go run ../cmd/generate -models github.com/go-telegram/bot/models -output wrap_gen.go
package wrap
