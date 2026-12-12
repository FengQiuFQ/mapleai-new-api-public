package common

import (
	"html"
	"regexp"
	"strings"
	"sync/atomic"
)

// Deployment branding defaults.
//
// The display name and logo are ordinary operator options ("SystemName" and
// "Logo"); this only changes what a database that never stored them starts
// with. A value saved from the admin console still wins, and the upstream
// project attribution rendered by the frontend is not affected.
func init() {
	if SystemName == "New API" {
		SystemName = "MapleAI"
	}
	if Logo == "" {
		Logo = "/maple-logo.svg"
	}
}

var (
	mapleIndexTitlePattern     = regexp.MustCompile(`(?s)<title>.*?</title>`)
	mapleIndexMetaTitlePattern = regexp.MustCompile(`(?s)<meta\s+name="title"\s+content="[^"]*"\s*/?>`)
	mapleIndexOGTitlePattern   = regexp.MustCompile(`(?s)<meta\s+property="og:title"\s+content="[^"]*"\s*/?>`)
	mapleIndexOGSitePattern    = regexp.MustCompile(`(?s)<meta\s+property="og:site_name"\s+content="[^"]*"\s*/?>`)
)

// MapleBrandedIndex serves the HTML shell with its title set to the configured
// system name, so the tab title and link previews carry the operator's name
// before the scripts load. The frontend already applies the same name once it
// has started; the embedded page itself is not changed.
type MapleBrandedIndex struct {
	source []byte
	cached atomic.Pointer[mapleBrandedPage]
}

type mapleBrandedPage struct {
	name string
	page []byte
}

func NewMapleBrandedIndex(indexPage []byte) *MapleBrandedIndex {
	return &MapleBrandedIndex{source: indexPage}
}

// Page returns the shell for the current system name. It is rebuilt only when
// the name changes.
func (b *MapleBrandedIndex) Page() []byte {
	OptionMapRWMutex.RLock()
	name := strings.TrimSpace(SystemName)
	OptionMapRWMutex.RUnlock()
	if name == "" {
		return b.source
	}
	if cached := b.cached.Load(); cached != nil && cached.name == name {
		return cached.page
	}
	escaped := html.EscapeString(name)
	page := mapleIndexTitlePattern.ReplaceAllLiteral(b.source, []byte("<title>"+escaped+"</title>"))
	page = mapleIndexMetaTitlePattern.ReplaceAllLiteral(page, []byte(`<meta name="title" content="`+escaped+`" />`))
	page = mapleIndexOGTitlePattern.ReplaceAllLiteral(page, []byte(`<meta property="og:title" content="`+escaped+`" />`))
	page = mapleIndexOGSitePattern.ReplaceAllLiteral(page, []byte(`<meta property="og:site_name" content="`+escaped+`" />`))
	b.cached.Store(&mapleBrandedPage{name: name, page: page})
	return page
}
