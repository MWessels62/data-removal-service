package web

import "html/template"

// summaryHTML is the weekly summary in the app's light theme. Mail apps
// ignore stylesheets, web fonts and oklch(), so it is tables with inline
// styles and the theme's colours (tokens.css, .light) as hex. Opacity isn't
// reliable either: the wordmark's fading letters are pre-blended colours.
var summaryHTML = template.Must(template.New("summary").Funcs(template.FuncMap{
	"dotColour": func(tone string) string {
		switch tone {
		case "success":
			return "#006a48"
		case "warning":
			return "#844b00"
		case "error":
			return "#b21f41"
		}
		return "#55556e"
	},
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{.AppName}} weekly summary</title>
</head>
<body style="margin:0;padding:0;background:#f5f5fc;">
<div style="display:none;max-height:0;overflow:hidden;">This week: {{.RepliesText}} and {{.SentText}}.</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#f5f5fc;">
<tr><td align="center" style="padding:28px 12px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:560px;font-family:Figtree,-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#141327;">

<!-- Header: the app's logo and wordmark -->
<tr><td style="padding:0 4px 18px;">
<table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
<td style="width:28px;height:28px;background:#14132b;border-radius:7px;" align="center" valign="middle">
<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:0 auto;">
<tr><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#9d92ff;"></div></td><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#7b73c6;"></div></td><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#514c86;"></div></td></tr>
<tr><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#7b73c6;"></div></td><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#514c86;"></div></td><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#302e58;"></div></td></tr>
<tr><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#514c86;"></div></td><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#302e58;"></div></td><td style="padding:1px;"><div style="width:5px;height:5px;border-radius:3px;background:#1f1e3f;"></div></td></tr>
</table>
</td>
<td style="padding-left:8px;font-size:18px;font-weight:600;letter-spacing:-0.035em;color:#141327;">expu<span style="color:#5a5968;">n</span><span style="color:#94949e;">g</span><span style="color:#c3c3c9;">e</span></td>
</tr></table>
</td></tr>

<!-- Card -->
<tr><td style="background:#fdfdff;border:1px solid #d6d6e4;border-radius:12px;padding:24px;">
<p style="margin:0;font-size:12px;font-weight:600;letter-spacing:.04em;text-transform:uppercase;color:#55556e;">Weekly summary</p>
<h1 style="margin:4px 0 0;font-size:24px;line-height:1.25;font-weight:600;color:#141327;">{{if .Waiting}}{{if eq .Waiting 1}}1 thing needs you{{else}}{{.Waiting}} things need you{{end}}{{else}}Nothing needs you{{end}}</h1>
<p style="margin:4px 0 0;font-size:14px;color:#333349;">Your week, up to {{.Date}}</p>

<!-- Stat tiles, as on the Pipeline page -->
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="margin-top:20px;border:1px solid #d6d6e4;border-radius:12px;border-collapse:separate;overflow:hidden;">
<tr>
<td width="33%" style="padding:10px 14px;border-right:1px solid #e7e7f1;"><span style="font-size:13px;color:#333349;">Needs you</span><br><span style="font-family:'Geist Mono',ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:20px;font-weight:500;color:{{if .Waiting}}#844b00{{else}}#141327{{end}};">{{.Waiting}}</span></td>
<td width="33%" style="padding:10px 14px;border-right:1px solid #e7e7f1;"><span style="font-size:13px;color:#333349;">Replies</span><br><span style="font-family:'Geist Mono',ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:20px;font-weight:500;color:#141327;">{{.Replies}}</span></td>
<td width="34%" style="padding:10px 14px;"><span style="font-size:13px;color:#333349;">Requests sent</span><br><span style="font-family:'Geist Mono',ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:20px;font-weight:500;color:#141327;">{{.Sent}}</span></td>
</tr>
</table>
<p style="margin:6px 0 0;font-size:12px;color:#55556e;">In the last 7 days.</p>

<!-- What's next, as on the Dashboard -->
<h2 style="margin:24px 0 4px;font-size:17px;font-weight:600;color:#141327;">What&rsquo;s next</h2>
{{if .Steps}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0">
{{range $i, $s := .Steps}}
<tr>
<td width="18" valign="middle" style="padding:10px 0;{{if $i}}border-top:1px solid #e7e7f1;{{end}}"><div style="width:10px;height:10px;border-radius:5px;background:{{dotColour $s.Tone}};"></div></td>
<td valign="middle" style="padding:10px 8px 10px 0;font-size:15px;color:#141327;{{if $i}}border-top:1px solid #e7e7f1;{{end}}">{{$s.Text}}</td>
<td align="right" valign="middle" style="padding:10px 0;white-space:nowrap;{{if $i}}border-top:1px solid #e7e7f1;{{end}}"><a href="{{$.AppURL}}{{$s.URL}}" style="display:inline-block;padding:7px 14px;border:1px solid #d6d6e4;border-radius:8px;background:#fdfdff;color:#141327;font-size:14px;font-weight:600;text-decoration:none;">{{$s.Action}}</a></td>
</tr>
{{end}}
</table>
{{else}}
<p style="margin:8px 0 0;font-size:15px;color:#333349;">Nothing needs you right now. Brokers usually reply within 1 to 30 days; anything that comes in will be listed here next week.</p>
{{end}}

<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin-top:24px;"><tr>
<td style="border-radius:8px;background:#5443db;"><a href="{{.AppURL}}/" style="display:inline-block;padding:10px 18px;color:#fcfbfe;font-size:14px;font-weight:600;text-decoration:none;border-radius:8px;">Open {{.AppName}}</a></td>
</tr></table>
</td></tr>

<!-- Footer -->
<tr><td style="padding:16px 4px 0;font-size:12px;line-height:1.5;color:#55556e;">
The buttons open {{.AppName}} on this computer, while <span style="font-family:'Geist Mono',ui-monospace,Menlo,Consolas,monospace;">delistd serve</span> is running.<br>
You get this because the weekly summary is on: Settings &gt; Sending &gt; Automation. Turn it off there.
</td></tr>

</table>
</td></tr>
</table>
</body>
</html>
`))
