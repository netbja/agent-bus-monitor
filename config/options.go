package config

import (
	"slices"
	"strings"
)

// Fixed lists (language-picker): a key whose values are a known set offers
// them through Options, for a page to show as a list rather than free text.

// Option is one value of a key's fixed list: the value written, and how a
// list shows it next to the value.
type Option struct {
	Value string
	Label string
}

// Choices is k's fixed list of values, nil when it has none.
func (k *Key) Choices() []Option {
	if k.Options == nil {
		return nil
	}
	return k.Options()
}

// Search is what a list searches o by: its label, and its label without
// accents, lower case (busmon's list: francais finds Français).
func (o Option) Search() string { return o.Label + " " + FoldAccents(o.Label) }

// accentFold maps the accented Latin letters to their base letter.
var accentFold = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a", "ă", "a", "ą", "a",
	"ç", "c", "č", "c", "ć", "c", "ď", "d", "ḓ", "d",
	"è", "e", "é", "e", "ê", "e", "ë", "e", "ē", "e", "ě", "e", "ę", "e", "ẽ", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ĩ", "i", "ī", "i",
	"ñ", "n", "ň", "n", "ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "ō", "o", "ő", "o",
	"ř", "r", "š", "s", "ș", "s", "ş", "s", "ť", "t", "ț", "t",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ũ", "u", "ū", "u", "ů", "u", "ű", "u",
	"ý", "y", "ÿ", "y", "ž", "z", "ŵ", "w", "ļ", "l", "ł", "l", "ğ", "g", "ı", "i", "ə", "e")

// FoldAccents is s lower-cased, its accented Latin letters plain.
func FoldAccents(s string) string { return accentFold.Replace(strings.ToLower(s)) }

// values is Options for a list of plain words, each its own label.
func values(vs ...string) func() []Option {
	return func() []Option {
		out := make([]Option, len(vs))
		for i, v := range vs {
			out[i] = Option{Value: v, Label: v}
		}
		return out
	}
}

// labelled is Options from value, label pairs: a value that is no plain word
// (clock12) with how it reads (today 1:59 PM).
func labelled(pairs ...string) func() []Option {
	return func() []Option {
		out := make([]Option, 0, len(pairs)/2)
		for i := 0; i+1 < len(pairs); i += 2 {
			out = append(out, Option{Value: pairs[i], Label: pairs[i+1]})
		}
		return out
	}
}

// optionsRule is the file rule of a key that declares Options and no rule of
// its own (config-closed-sets §3.3): a single value is one of the options; a
// list is a subset, no value twice. Its refusal names the options, a label
// beside a value it differs from.
func optionsRule(k *Key) func(any) (any, string) {
	opts := k.Options()
	words := make([]string, len(opts))
	for i, o := range opts {
		words[i] = o.Value
		if o.Label != "" && o.Label != o.Value {
			words[i] += " (" + o.Label + ")"
		}
	}
	is := func(s string) bool {
		return slices.ContainsFunc(opts, func(o Option) bool { return o.Value == s })
	}
	if k.List {
		return fileNameList("want a list of: "+strings.Join(words, ", "), is)
	}
	want := "want " + words[0]
	if n := len(words); n > 1 {
		want = "want " + strings.Join(words[:n-1], ", ") + " or " + words[n-1]
	}
	return func(v any) (any, string) {
		if s, ok := v.(string); ok && is(s) {
			return s, ""
		}
		return nil, want
	}
}

// The registry's keys with Options and no file rule take optionsRule.
func init() {
	for _, k := range Keys {
		if k.Options != nil && k.file == nil {
			k.file = optionsRule(k)
		}
	}
}
