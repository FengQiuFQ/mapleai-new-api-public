package common

import (
	"bytes"
	"fmt"
	"html/template"
	"net/url"
)

// EmailTemplate contains plain text. HTMLContent is only for existing, internally
// generated notification markup; callers must escape interpolated values first.
type EmailTemplate struct {
	Language    string
	Brand       string
	BannerURL   string
	Title       string
	Intro       string
	Code        string
	CodeLabel   string
	Validity    string
	ActionLabel string
	ActionURL   string
	LinkHint    string
	Paragraphs  []string
	Details     []EmailDetail
	Footer      string
	HTMLContent template.HTML
}

type EmailDetail struct {
	Label string
	Value string
}

var brandedEmailTemplate = template.Must(template.New("email").Parse(`<!doctype html>
<html lang="{{.Language}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark"><title>{{.Title}}</title>
<style>
@media (prefers-color-scheme: dark) { .mail-page { background:#141418!important; } .mail-card { background:#1d1d24!important;border-color:#36363e!important; } .mail-text { color:#f0f0f5!important; } .mail-muted { color:#b4b4c1!important; } .mail-code { background:#17171e!important;border-color:#3b3b46!important;color:#f0f0f5!important; } .mail-link { color:#f0ad87!important; } }
@media only screen and (max-width: 600px) { .mail-shell { padding:24px 12px!important; } .mail-body { padding:28px 22px!important; } .mail-heading { font-size:23px!important; } .mail-digits { font-size:32px!important;letter-spacing:4px!important; } }
</style></head><body class="mail-page" style="margin:0;padding:0;background:#f5f5f7;color:#202027;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI','Microsoft YaHei',Arial,sans-serif;-webkit-text-size-adjust:100%;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;"><tr><td class="mail-shell" align="center" style="padding:48px 20px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px;border-collapse:collapse;"><tr><td style="padding:0 8px 24px;font-size:19px;font-weight:700;letter-spacing:-.4px;" class="mail-text">{{if .BannerURL}}<div style="display:inline-block;box-sizing:border-box;max-width:100%;padding:12px 16px;background:#141418;border-radius:12px;"><img src="{{.BannerURL}}" alt="{{.Brand}}" width="280" style="display:block;width:100%;max-width:280px;height:auto;border:0;"></div>{{else}}{{.Brand}}{{end}}</td></tr>
<tr><td class="mail-card mail-body" style="background:#fff;border:1px solid #e5e5eb;border-radius:18px;padding:36px;">
<h1 class="mail-text mail-heading" style="margin:0 0 18px;color:#202027;font-size:26px;line-height:1.4;font-weight:650;letter-spacing:-.6px;">{{.Title}}</h1>
{{if .Intro}}<p class="mail-muted" style="margin:0 0 24px;color:#71717b;font-size:15px;line-height:1.8;">{{.Intro}}</p>{{end}}
{{if .Code}}<div class="mail-code" style="background:#f7f7f9;border:1px solid #e5e5eb;border-radius:12px;padding:20px 12px;text-align:center;margin:0 0 20px;color:#202027;"><div class="mail-muted" style="font-size:12px;color:#71717b;line-height:1.5;margin-bottom:10px;">{{.CodeLabel}}</div><div class="mail-digits" dir="ltr" style="font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:38px;font-weight:700;letter-spacing:6px;line-height:1.4;user-select:all;">{{.Code}}</div></div>{{end}}
{{if .Validity}}<p class="mail-muted" style="margin:0 0 24px;color:#71717b;font-size:13px;line-height:1.8;">{{.Validity}}</p>{{end}}
{{if .ActionURL}}
<table role="presentation" cellpadding="0" cellspacing="0" style="margin:0 0 24px;">
<tr><td bgcolor="#bd5630" style="border-radius:9px;">
<a href="{{.ActionURL}}" style="display:inline-block;padding:13px 24px;color:#fff;text-decoration:none;font-size:14px;font-weight:600;line-height:20px;">{{.ActionLabel}}</a>
</td></tr></table>
<p class="mail-muted" style="margin:0 0 10px;color:#71717b;font-size:12px;line-height:1.8;">{{.LinkHint}}</p>
<p style="margin:0 0 24px;font-size:12px;line-height:1.8;overflow-wrap:anywhere;word-break:break-all;">
<a class="mail-link" href="{{.ActionURL}}" style="color:#bd5630;text-decoration:underline;">
{{.ActionURL}}
</a></p>
{{end}}
{{if .Details}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;margin:0 0 24px;table-layout:fixed;">
{{range .Details}}<tr><td class="mail-muted" style="width:30%;padding:8px 12px 8px 0;vertical-align:top;font-size:13px;line-height:1.7;color:#71717b;">{{.Label}}</td><td class="mail-text" style="padding:8px 0;vertical-align:top;font-size:14px;line-height:1.7;overflow-wrap:anywhere;word-break:break-word;color:#202027;">{{.Value}}</td></tr>
{{end}}</table>{{end}}
{{range .Paragraphs}}<p class="mail-muted" style="margin:0 0 16px;color:#71717b;font-size:14px;line-height:1.8;">{{.}}</p>{{end}}
{{if .HTMLContent}}<div class="mail-muted" style="font-size:14px;color:#71717b;line-height:1.8;overflow-wrap:anywhere;">{{.HTMLContent}}</div>{{end}}
</td></tr><tr><td class="mail-muted" style="padding:22px 8px 0;color:#8a8a96;font-size:12px;line-height:1.8;">{{.Footer}}</td></tr></table>
</td></tr></table></body></html>`))

// RenderEmailTemplate keeps codes selectable text and escapes all plain fields.
// Only absolute HTTP(S) image and action links are accepted, including their full query.
func RenderEmailTemplate(message EmailTemplate) (string, error) {
	for _, rawURL := range []string{message.ActionURL, message.BannerURL} {
		if rawURL == "" {
			continue
		}
		link, err := url.Parse(rawURL)
		if err != nil || link.Host == "" || (link.Scheme != "https" && link.Scheme != "http") || link.User != nil {
			return "", fmt.Errorf("invalid email URL")
		}
	}
	var output bytes.Buffer
	if err := brandedEmailTemplate.Execute(&output, message); err != nil {
		return "", err
	}
	return output.String(), nil
}
