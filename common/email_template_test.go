package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmailTemplateEscapesTextAndPreservesHexCodeAndCompleteURL(t *testing.T) {
	link := "https://mapleai.example/user/reset?email=a%2Bb%40example.com&token=reset-token"
	content, err := RenderEmailTemplate(EmailTemplate{
		Language: "zh-CN", Brand: `MapleAI <img src=x>`, Title: `Verify <script>alert(1)</script>`,
		Intro: `A & B`, Code: "8c291a", CodeLabel: "验证码", Validity: "10 分钟内有效",
		ActionLabel: "重置密码", ActionURL: link, LinkHint: "复制完整链接",
		Paragraphs: []string{`<iframe src="remote">`}, Footer: "自动通知",
	})
	require.NoError(t, err)
	assert.Contains(t, content, "8c291a</div>")
	assert.Equal(t, 1, strings.Count(content, "8c291a"), "code stays one copyable text node")
	assert.Contains(t, content, "email=a%2Bb%40example.com&amp;token=reset-token")
	assert.NotContains(t, content, "<script>")
	assert.NotContains(t, content, "<img")
	assert.NotContains(t, content, "<iframe")
	assert.Contains(t, content, "&lt;img src=x&gt;")
	assert.Contains(t, content, "prefers-color-scheme: dark")
	assert.Contains(t, content, "max-width: 600px")
	assert.Contains(t, content, `role="presentation"`)
}

func TestEmailTemplateRejectsUnsafeOrIncompleteActionURL(t *testing.T) {
	for _, link := range []string{"/user/reset", "javascript:alert(1)", "data:text/html,test", "https:///reset", "https://user:password@mapleai.example/reset"} {
		t.Run(link, func(t *testing.T) {
			content, err := RenderEmailTemplate(EmailTemplate{ActionURL: link})
			require.Error(t, err)
			assert.Empty(t, content)
		})
	}
}

func TestEmailTemplateNoticeHasNoVerificationOrActionFields(t *testing.T) {
	content, err := RenderEmailTemplate(EmailTemplate{Brand: "MapleAI", Title: "账户通知", Paragraphs: []string{"密码已更新。"}})
	require.NoError(t, err)
	assert.NotContains(t, content, `dir="ltr"`)
	assert.NotContains(t, content, "href=")
	assert.Contains(t, content, "密码已更新。")
}

func TestEmailTemplateDetailsEscapeAndWrapPolicyMetadata(t *testing.T) {
	content, err := RenderEmailTemplate(EmailTemplate{Title: "Cyber", Details: []EmailDetail{
		{Label: "Group", Value: strings.Repeat("企业", 40)},
		{Label: "<script>", Value: `<img src=x onerror=alert(1)>`},
		{Label: "Count", Value: "5 / 5"},
	}})
	require.NoError(t, err)
	assert.Contains(t, content, "&lt;script&gt;")
	assert.NotContains(t, content, "<img src=x")
	assert.Contains(t, content, "5 / 5")
	assert.Contains(t, content, "table-layout:fixed")
	for _, line := range strings.Split(content, "\n") {
		assert.LessOrEqual(t, len(line), 998)
	}
}

func TestEmailTemplateUsesProvidedWebsiteBanner(t *testing.T) {
	content, err := RenderEmailTemplate(EmailTemplate{Brand: "MapleAI", BannerURL: "https://mapleai.example/maple-mail-banner.png"})
	require.NoError(t, err)
	assert.Contains(t, content, `<img src="https://mapleai.example/maple-mail-banner.png"`)
	assert.Contains(t, content, `alt="MapleAI" width="280"`)
	assert.Contains(t, content, "max-width:280px;height:auto")
	assert.Contains(t, content, "padding:12px 16px;background:#141418;border-radius:12px")
	assert.NotContains(t, content, ">M</span>")
}

func TestEmailTemplateKeepsResetMarkupLinesWithinSMTPLimit(t *testing.T) {
	link := "https://mapleai.example/user/reset?email=" + strings.Repeat("a", 128) + "%40example.com&token=" + strings.Repeat("b", 64)
	content, err := RenderEmailTemplate(EmailTemplate{Brand: "MapleAI", ActionURL: link, ActionLabel: "Reset password"})
	require.NoError(t, err)
	for _, line := range strings.Split(content, "\n") {
		assert.LessOrEqual(t, len(line), 998, "HTML markup keeps generated reset links within the SMTP line limit")
	}
}
