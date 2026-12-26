package codeintel

// Languages is the short word of each pinned server's language, by server:
// busmon's lsp badge names a language by it (dev-review §E2). A server the
// relay can launch has one (TestEveryServerHasALanguage).
var Languages = map[string]string{
	"gopls": "go",
}
