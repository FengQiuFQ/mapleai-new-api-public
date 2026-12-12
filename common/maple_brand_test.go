package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMapleBrandedIndexUsesConfiguredSystemName(t *testing.T) {
	const shell = `<!doctype html><html><head>
    <title>Default</title>
    <meta name="title" content="Default" />
    <meta property="og:title" content="Default" />
    <meta property="og:site_name" content="Default" />
    <meta property="og:description" content="Share preview" />
    <meta
      name="description"
      content="Gateway"
    />
    <script>var theme = 'system'</script>
  </head><body><div id="root"></div></body></html>`

	original := SystemName
	t.Cleanup(func() {
		OptionMapRWMutex.Lock()
		SystemName = original
		OptionMapRWMutex.Unlock()
	})
	setName := func(name string) {
		OptionMapRWMutex.Lock()
		SystemName = name
		OptionMapRWMutex.Unlock()
	}
	index := NewMapleBrandedIndex([]byte(shell))

	setName("MapleAI")
	page := string(index.Page())
	assert.Contains(t, page, "<title>MapleAI</title>")
	assert.Contains(t, page, `<meta name="title" content="MapleAI" />`)
	assert.Contains(t, page, `<meta property="og:title" content="MapleAI" />`)
	assert.Contains(t, page, `<meta property="og:site_name" content="MapleAI" />`)
	assert.NotContains(t, page, "Default")
	// Everything outside the branding tags is served unchanged, including the
	// inline script whose hash the Content-Security-Policy pins.
	assert.Contains(t, page, `content="Gateway"`)
	assert.Contains(t, page, `<meta property="og:description" content="Share preview" />`)
	assert.Contains(t, page, "<script>var theme = 'system'</script>")

	// A renamed site is picked up without a restart, and markup in the name
	// cannot break out of the tags.
	setName(`A&B "</title><script>alert(1)</script>`)
	page = string(index.Page())
	assert.Contains(t, page, "<title>A&amp;B &#34;&lt;/title&gt;&lt;script&gt;alert(1)&lt;/script&gt;</title>")
	assert.Contains(t, page, `<meta property="og:title" content="A&amp;B &#34;&lt;/title&gt;&lt;script&gt;alert(1)&lt;/script&gt;" />`)
	assert.Contains(t, page, `<meta property="og:site_name" content="A&amp;B &#34;&lt;/title&gt;&lt;script&gt;alert(1)&lt;/script&gt;" />`)
	assert.NotContains(t, page, "<script>alert(1)</script>")

	// An empty name leaves the embedded page as it is.
	setName("  ")
	require.Equal(t, shell, string(index.Page()))
}
