// Package uitext selects desktop diagnostics. The CLI keeps its original
// language and never needs to initialize the windowing runtime.
package uitext

import "sync/atomic"

var english atomic.Bool

func SetLocale(tag string) { english.Store(tag == "en") }

func Pick(zh, en string) string {
	if english.Load() {
		return en
	}
	return zh
}
