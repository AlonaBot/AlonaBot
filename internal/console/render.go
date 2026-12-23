package console

import (
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const (
	defaultTerminalWidth = 80
	minWrapWidth         = 24
	railPrefixWidth      = 2 // "│ " 占 2 列。
)

// 标准 ANSI 16 色与样式控制序列，适配深浅终端主题。
const (
	sgrReset     = "\x1b[0m"
	sgrBold      = "\x1b[1m"
	sgrDim       = "\x1b[2m"
	sgrItalic    = "\x1b[3m"
	sgrUnderline = "\x1b[4m"
	sgrStrike    = "\x1b[9m"
	sgrYellow    = "\x1b[33m"
	sgrBlue      = "\x1b[34m"
	sgrMagenta   = "\x1b[35m"
	sgrCyan      = "\x1b[36m"
)

// style 在启用颜色时包裹 ANSI 序列，否则返回原文。
func style(color bool, codes, text string) string {
	if !color || text == "" || codes == "" {
		return text
	}
	return codes + text + sgrReset
}

// renderBanner 生成交互终端的紧凑就绪头（2–3 行），向开发者呈现监听地址、组件数和基本用法。
func renderBanner(color bool, listenAddr string, activeComponents int, stderrLevel slog.Level) string {
	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(style(color, sgrBold+sgrCyan, "AlonaBot Console"))
	b.WriteByte('\n')

	var meta []string
	if listenAddr != "" {
		meta = append(meta, "http://"+listenAddr)
	}
	componentUnit := "components"
	if activeComponents == 1 {
		componentUnit = "component"
	}
	meta = append(meta, fmt.Sprintf("%d active %s", activeComponents, componentUnit))
	meta = append(meta, "stderr: "+formatLogLevel(stderrLevel))
	b.WriteString(style(color, sgrDim, strings.Join(meta, " · ")))
	b.WriteByte('\n')
	b.WriteString(style(color, sgrDim, "Type a message, #N for buttons, Ctrl+C to exit"))
	b.WriteString("\n\n")
	return b.String()
}

// formatLogLevel 将 slog 级别格式化为小写英文名称。
func formatLogLevel(level slog.Level) string {
	switch {
	case level >= logging.LevelCritical:
		return "critical"
	case level >= slog.LevelError:
		return "error"
	case level >= slog.LevelWarn:
		return "warn"
	case level >= slog.LevelInfo:
		return "info"
	default:
		return "debug"
	}
}

// renderPrompt 生成交互输入提示符。
func renderPrompt(color bool) string {
	return style(color, sgrBold+sgrBlue, "you") + " " + style(color, sgrDim, "›") + " "
}

// renderInvalidButton 生成无效回调按钮编号的提示；非 TTY 保留原有纯文本契约。
func renderInvalidButton(terminal, color bool, input string, available int) string {
	if !terminal {
		return "Invalid callback button number.\n"
	}
	msg := "No active callback buttons."
	if available == 1 {
		msg = fmt.Sprintf("No button %s (available: #1).", sanitizeInline(input))
	} else if available > 1 {
		msg = fmt.Sprintf("No button %s (available: #1–#%d).", sanitizeInline(input), available)
	}
	return style(color, sgrYellow, "!") + " " + style(color, sgrDim, msg) + "\n\n"
}

// plainText 只为引用添加可见标记，沿用其他正文的纯文本输出。
func plainText(s message.TextSegment) string {
	for _, e := range s.Entities {
		if e.Type == message.EntityBlockquote || e.Type == message.EntityExpandableBlockquote {
			return renderRichText(false, s)
		}
	}
	return s.Text
}

// renderPlainMessage 按非 TTY 兼容契约渲染纯文本消息与按钮编号。
func renderPlainMessage(edited bool, chain message.Chain) (string, []message.Button, bool) {
	var text strings.Builder
	if edited {
		text.WriteString("(edited) ")
	}
	var buttons []message.Button
	hasButtons := false
	for _, segment := range chain {
		switch s := segment.(type) {
		case message.TextSegment:
			text.WriteString(plainText(s))
		case message.ImageSegment:
			text.WriteString("[image]" + captionSuffix(s.Caption, s.CaptionEntities))
		case message.FileSegment:
			fmt.Fprintf(&text, "[file: %s]%s", s.Filename, captionSuffix(s.Caption, s.CaptionEntities))
		case message.VideoSegment:
			text.WriteString("[video]" + captionSuffix(s.Caption, s.CaptionEntities))
		case message.VoiceSegment:
			text.WriteString("[voice]" + captionSuffix(s.Caption, s.CaptionEntities))
		case message.MentionSegment:
			text.WriteString("[mention]")
		case message.ReferenceSegment:
			text.WriteString("[reference]")
		case message.ForwardSegment:
			text.WriteString("[forward]")
		case message.ExtensionSegment:
			text.WriteString("[extension]")
		case message.ButtonsSegment:
			hasButtons = true
			for _, row := range s.Rows {
				buttons = append(buttons, row...)
			}
		}
	}
	if !strings.HasSuffix(text.String(), "\n") {
		text.WriteByte('\n')
	}

	var callbacks []message.Button
	for _, button := range buttons {
		if button.URL != "" {
			fmt.Fprintf(&text, "%s <%s>\n", button.Label, button.URL)
		} else {
			callbacks = append(callbacks, button)
			fmt.Fprintf(&text, "#%d %s\n", len(callbacks), button.Label)
		}
	}
	return text.String(), callbacks, hasButtons
}

// renderBotMessage 生成交互终端下的完整 Bot 回复块、可回调按钮列表及是否携带按钮片段。
func renderBotMessage(color bool, width int, at time.Time, edited bool, chain message.Chain, lookup func(string) (messageSummary, bool)) (string, []message.Button, bool) {
	// 1. 构造轻量角色头：● bot  HH:MM [edited]。
	var out strings.Builder
	out.WriteString(style(color, sgrCyan, "●"))
	out.WriteByte(' ')
	out.WriteString(style(color, sgrBold, consoleAccountID))
	out.WriteString("  ")
	out.WriteString(style(color, sgrDim, at.Local().Format("15:04")))
	if edited {
		out.WriteString("  ")
		out.WriteString(style(color, sgrYellow, "edited"))
	}
	out.WriteByte('\n')

	// 2. 按顺序渲染引用块、正文片段与媒体卡片，同时汇总按钮行。
	var body strings.Builder
	var buttonRows [][]message.Button
	hasButtons := false
	for _, segment := range chain {
		switch s := segment.(type) {
		case message.ReferenceSegment:
			ensureBlockBreak(&body)
			body.WriteString(renderQuoteBlock(color, s, lookup))
			body.WriteByte('\n')
		case message.TextSegment:
			body.WriteString(renderRichText(color, s))
		case message.MentionSegment:
			body.WriteString(renderMention(color, s))
		case message.ImageSegment:
			ensureBlockBreak(&body)
			body.WriteString(renderImage(color, s))
			body.WriteByte('\n')
		case message.VideoSegment:
			ensureBlockBreak(&body)
			body.WriteString(renderVideo(color, s))
			body.WriteByte('\n')
		case message.VoiceSegment:
			ensureBlockBreak(&body)
			body.WriteString(renderVoice(color, s))
			body.WriteByte('\n')
		case message.FileSegment:
			ensureBlockBreak(&body)
			body.WriteString(renderFile(color, s))
			body.WriteByte('\n')
		case message.ForwardSegment:
			ensureBlockBreak(&body)
			body.WriteString(renderForward(color, s))
			body.WriteByte('\n')
		case message.ExtensionSegment:
			ensureBlockBreak(&body)
			body.WriteString(renderExtension(color, s))
			body.WriteByte('\n')
		case message.ButtonsSegment:
			hasButtons = true
			buttonRows = append(buttonRows, s.Rows...)
		}
	}

	// 3. 收集可回调按钮编号并按终端宽度排布按钮行。
	var callbacks []message.Button
	var buttonLines []string
	if len(buttonRows) > 0 {
		maxLineWidth := max(width-railPrefixWidth, minWrapWidth)
		buttonLines, callbacks = renderButtonRows(color, maxLineWidth, buttonRows)
	}

	bodyText := strings.TrimRight(body.String(), "\n")
	rail := style(color, sgrDim, "│") + " "
	if bodyText != "" {
		for line := range strings.SplitSeq(bodyText, "\n") {
			if line == "" {
				out.WriteString(style(color, sgrDim, "│"))
				out.WriteByte('\n')
				continue
			}
			out.WriteString(rail)
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	if len(buttonLines) > 0 {
		if bodyText != "" {
			out.WriteString(style(color, sgrDim, "│"))
			out.WriteByte('\n')
		}
		for _, line := range buttonLines {
			out.WriteString(rail)
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	if bodyText == "" && len(buttonLines) == 0 {
		out.WriteString(rail)
		out.WriteString(style(color, sgrDim, "(empty message)"))
		out.WriteByte('\n')
	}
	out.WriteByte('\n')
	return out.String(), callbacks, hasButtons
}

// ensureBlockBreak 在已写入行内文本且未换行时补一个换行，避免块级片段紧贴在行尾。
func ensureBlockBreak(b *strings.Builder) {
	if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
		b.WriteByte('\n')
	}
}

type textRun struct {
	startUTF16 uint32
	endUTF16   uint32
	text       string
}

type entitySpan struct {
	entity     message.TextEntity
	startUTF16 uint32
	endUTF16   uint32
}

// renderRichText 按 UTF-16 偏移渲染 TextEntity，并对文本净化终端控制序列。
func renderRichText(color bool, seg message.TextSegment) string {
	if len(seg.Entities) == 0 {
		return sanitizeText(seg.Text)
	}

	// 1. 预扫描 UTF-16 码元区间，保证多字节字符和代理对上的实体边界准确。
	runs := make([]textRun, 0, len(seg.Text))
	var totalUTF16 uint32
	raw := seg.Text
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRuneInString(raw[i:])
		if r == '\r' && i+size < len(raw) && raw[i+size] == '\n' {
			// \r\n 合并为 \n，同时保持 UTF-16 位置与原文一致。
			runs = append(runs, textRun{startUTF16: totalUTF16, endUTF16: totalUTF16 + 1, text: ""})
			totalUTF16++
			i += size
			continue
		}
		w := uint32(utf16.RuneLen(r))
		if w == 0 {
			w = 1
		}
		runs = append(runs, textRun{startUTF16: totalUTF16, endUTF16: totalUTF16 + w, text: sanitizeRune(r)})
		totalUTF16 += w
		i += size
	}

	// 2. 归一化有效实体区间，先拆出块级 EntityPre 与行内实体。
	spans := make([]entitySpan, 0, len(seg.Entities))
	var preSpans []entitySpan
	for _, e := range seg.Entities {
		if e.LengthUTF16 == 0 || e.OffsetUTF16 >= totalUTF16 {
			continue
		}
		end := min(e.OffsetUTF16+e.LengthUTF16, totalUTF16)
		sp := entitySpan{entity: e, startUTF16: e.OffsetUTF16, endUTF16: end}
		if e.Type == message.EntityPre {
			preSpans = append(preSpans, sp)
		} else {
			spans = append(spans, sp)
		}
	}
	slices.SortFunc(preSpans, func(a, b entitySpan) int {
		if a.startUTF16 != b.startUTF16 {
			if a.startUTF16 < b.startUTF16 {
				return -1
			}
			return 1
		}
		if a.endUTF16 < b.endUTF16 {
			return -1
		}
		if a.endUTF16 > b.endUTF16 {
			return 1
		}
		return 0
	})

	// 3. 逐段渲染非代码块区间与独立代码块，代码块保留缩进与可选语言标签。
	var out strings.Builder
	var cursor uint32
	for _, pre := range preSpans {
		if pre.startUTF16 < cursor {
			continue
		}
		if pre.startUTF16 > cursor {
			out.WriteString(renderInlineRange(color, runs, spans, cursor, pre.startUTF16))
		}
		ensureBlockBreak(&out)
		code := collectRangeText(runs, pre.startUTF16, pre.endUTF16)
		out.WriteString(renderCodeBlock(color, pre.entity.Language, code))
		cursor = pre.endUTF16
	}
	if cursor < totalUTF16 {
		out.WriteString(renderInlineRange(color, runs, spans, cursor, totalUTF16))
	}
	return out.String()
}

// renderInlineRange 渲染指定 UTF-16 区间内的行内实体叠加与链接/剧透标记。
func renderInlineRange(color bool, runs []textRun, spans []entitySpan, from, to uint32) string {
	// 收集区间内的所有实体起止边界，分段重算活跃样式。
	boundaries := []uint32{from, to}
	for _, sp := range spans {
		if sp.endUTF16 <= from || sp.startUTF16 >= to {
			continue
		}
		boundaries = append(boundaries, max(sp.startUTF16, from), min(sp.endUTF16, to))
	}
	slices.Sort(boundaries)
	boundaries = slices.Compact(boundaries)

	var out strings.Builder
	for idx := 0; idx+1 < len(boundaries); idx++ {
		segStart, segEnd := boundaries[idx], boundaries[idx+1]
		if segStart >= segEnd {
			continue
		}
		chunk := collectRangeText(runs, segStart, segEnd)
		var codes strings.Builder
		codeEntity := false
		spoilerStart, spoilerEnd := false, false
		var closingLinks []entitySpan
		for _, sp := range spans {
			if sp.startUTF16 <= segStart && sp.endUTF16 >= segEnd {
				switch sp.entity.Type {
				case message.EntityBold:
					codes.WriteString(sgrBold)
				case message.EntityItalic:
					codes.WriteString(sgrItalic)
				case message.EntityUnderline:
					codes.WriteString(sgrUnderline)
				case message.EntityStrikethrough:
					codes.WriteString(sgrStrike)
				case message.EntitySpoiler:
					codes.WriteString(sgrDim)
					if sp.startUTF16 == segStart {
						spoilerStart = true
					}
					if sp.endUTF16 == segEnd {
						spoilerEnd = true
					}
				case message.EntityCode:
					codeEntity = true
					codes.WriteString(sgrYellow)
				case message.EntityTextLink:
					codes.WriteString(sgrUnderline + sgrBlue)
					if sp.endUTF16 == segEnd {
						closingLinks = append(closingLinks, sp)
					}
				case message.EntityBlockquote, message.EntityExpandableBlockquote:
					if sp.startUTF16 == segStart {
						if sp.entity.Type == message.EntityExpandableBlockquote {
							out.WriteString(">… ")
						} else {
							out.WriteString("> ")
						}
					}
				case message.EntityTextMention:
					codes.WriteString(sgrCyan)
				}
			}
		}

		if spoilerStart {
			out.WriteString(style(color, sgrDim, "||"))
		}
		if codeEntity && !color {
			out.WriteByte('`')
			out.WriteString(chunk)
			out.WriteByte('`')
		} else {
			out.WriteString(style(color, codes.String(), chunk))
		}
		if spoilerEnd {
			out.WriteString(style(color, sgrDim, "||"))
		}
		for _, link := range closingLinks {
			linkURL := sanitizeInline(link.entity.URL)
			if linkURL == "" {
				continue
			}
			visible := strings.TrimSpace(collectRangeText(runs, link.startUTF16, link.endUTF16))
			if visible != linkURL {
				out.WriteByte(' ')
				out.WriteString(style(color, sgrDim, "("+linkURL+")"))
			}
		}
	}
	return out.String()
}

// collectRangeText 拼接 [from, to) UTF-16 区间内的已净化文本。
func collectRangeText(runs []textRun, from, to uint32) string {
	var b strings.Builder
	for _, r := range runs {
		if r.endUTF16 <= from {
			continue
		}
		if r.startUTF16 >= to {
			break
		}
		b.WriteString(r.text)
	}
	return b.String()
}

// renderCodeBlock 以柔和边框渲染多行代码块及可选语言标签。
func renderCodeBlock(color bool, language, code string) string {
	var b strings.Builder
	header := "┌─"
	if lang := sanitizeInline(language); lang != "" {
		header += " " + lang
	}
	b.WriteString(style(color, sgrDim, header))
	b.WriteByte('\n')
	trimmed := strings.TrimSuffix(code, "\n")
	for line := range strings.SplitSeq(trimmed, "\n") {
		b.WriteString(style(color, sgrDim, "│ "))
		b.WriteString(style(color, sgrYellow, line))
		b.WriteByte('\n')
	}
	b.WriteString(style(color, sgrDim, "└─"))
	b.WriteByte('\n')
	return b.String()
}

// renderQuoteBlock 渲染消息引用摘要，优先使用入站快照，其次查询当前控制台会话缓存。
func renderQuoteBlock(color bool, seg message.ReferenceSegment, lookup func(string) (messageSummary, bool)) string {
	if seg.Snapshot != nil {
		sender := "message"
		if seg.Snapshot.Source != nil {
			if name := sanitizeInline(seg.Snapshot.Source.DisplayName); name != "" {
				sender = name
			} else if uid := sanitizeInline(seg.Snapshot.Source.ExternalUserID); uid != "" {
				sender = uid
			}
		}
		preview := summarizeChain(seg.Snapshot.Chain)
		return style(color, sgrDim, "╭─ ↩ "+sender+": "+preview)
	}
	if lookup != nil {
		if summary, ok := lookup(seg.Ref); ok && summary.preview != "" {
			return style(color, sgrDim, "╭─ ↩ "+summary.sender+": "+summary.preview)
		}
	}
	label := sanitizeInline(seg.Ref)
	if _, msgID, err := message.ParseRef(seg.Ref); err == nil && msgID != "" {
		label = "#" + sanitizeInline(msgID)
	}
	return style(color, sgrDim, "╭─ ↩ "+label)
}

// renderMention 渲染用户提及片段。
func renderMention(color bool, seg message.MentionSegment) string {
	name := sanitizeInline(seg.Display)
	if name == "" {
		name = sanitizeInline(seg.ExternalUserID)
	}
	if !strings.HasPrefix(name, "@") {
		name = "@" + name
	}
	return style(color, sgrCyan, name)
}

// captionSuffix 保留纯文本输出和转发摘要中原有的无格式媒体占位符。
func captionSuffix(caption string, entities []message.TextEntity) string {
	if len(entities) == 0 {
		return ""
	}
	return " " + renderCaption(false, caption, entities)
}

// renderImage 渲染图片片段摘要。
func renderImage(color bool, seg message.ImageSegment) string {
	return renderMediaBadge(color, "Image", mediaDetails(seg.Alt, renderCaption(color, seg.Caption, seg.CaptionEntities), seg.Source))
}

// renderVideo 渲染视频片段摘要。
func renderVideo(color bool, seg message.VideoSegment) string {
	label := "Video"
	if seg.Duration > 0 {
		label += " " + formatDuration(seg.Duration)
	}
	return renderMediaBadge(color, label, mediaDetails("", renderCaption(color, seg.Caption, seg.CaptionEntities), seg.Source))
}

// renderVoice 渲染语音片段摘要。
func renderVoice(color bool, seg message.VoiceSegment) string {
	label := "Voice"
	if seg.Duration > 0 {
		label += " " + formatDuration(seg.Duration)
	}
	return renderMediaBadge(color, label, mediaDetails("", renderCaption(color, seg.Caption, seg.CaptionEntities), seg.Source))
}

// renderFile 渲染文件片段摘要。
func renderFile(color bool, seg message.FileSegment) string {
	var parts []string
	if name := sanitizeInline(seg.Filename); name != "" {
		parts = append(parts, name)
	}
	mime := sanitizeInline(seg.MIME)
	if mime == "" {
		mime = sanitizeInline(seg.Source.MIME)
	}
	if mime != "" {
		parts = append(parts, "("+mime+")")
	}
	if caption := renderCaption(color, seg.Caption, seg.CaptionEntities); caption != "" {
		parts = append(parts, "· "+caption)
	}
	if url := sanitizeInline(seg.Source.HTTPSURL); url != "" {
		parts = append(parts, "("+url+")")
	}
	return renderMediaBadge(color, "File", strings.Join(parts, " "))
}

// renderMediaBadge 以统一的柔和徽章格式输出媒体摘要行。
func renderMediaBadge(color bool, badge, detail string) string {
	prefix := style(color, sgrMagenta, "["+badge+"]")
	if detail == "" {
		return prefix
	}
	return prefix + " " + style(color, sgrDim, detail)
}

// renderCaption 在压缩空白前按原文定位实体，保留链接地址。
func renderCaption(color bool, caption string, entities []message.TextEntity) string {
	return collapseWhitespace(renderRichText(color, message.TextSegment{Text: caption, Entities: entities}))
}

// mediaDetails 接收已渲染的说明，避免再次转义颜色序列。
func mediaDetails(alt, caption string, src message.MediaSource) string {
	var parts []string
	if a := sanitizeInline(alt); a != "" {
		parts = append(parts, a)
	}
	if caption != "" && caption != alt {
		parts = append(parts, caption)
	}
	var meta []string
	if m := sanitizeInline(src.MIME); m != "" {
		meta = append(meta, m)
	}
	if u := sanitizeInline(src.HTTPSURL); u != "" {
		meta = append(meta, u)
	}
	if len(meta) > 0 {
		parts = append(parts, "("+strings.Join(meta, " · ")+")")
	}
	return strings.Join(parts, " ")
}

// renderForward 展开合并转发条目，保留每条的来源和简化内容。
func renderForward(color bool, seg message.ForwardSegment) string {
	if len(seg.Items) == 0 {
		detail := ""
		if id := sanitizeInline(seg.PlatformForwardID); id != "" {
			detail = "#" + id
		}
		return renderMediaBadge(color, "Forward", detail)
	}
	var b strings.Builder
	b.WriteString(renderMediaBadge(color, "Forward", fmt.Sprintf("%d items", len(seg.Items))))
	for _, item := range seg.Items {
		b.WriteByte('\n')
		var meta []string
		if item.Source != nil {
			if name := sanitizeInline(item.Source.DisplayName); name != "" {
				meta = append(meta, name)
			} else if uid := sanitizeInline(item.Source.ExternalUserID); uid != "" {
				meta = append(meta, uid)
			}
		}
		if !item.OccurredAt.IsZero() {
			meta = append(meta, item.OccurredAt.Local().Format("15:04"))
		}
		content := summarizeChain(item.Chain)
		if content == "" && item.PlatformMessageID != "" {
			content = "#" + sanitizeInline(item.PlatformMessageID)
		}
		line := "  · "
		if len(meta) > 0 {
			line += strings.Join(meta, " ") + ": "
		}
		line += content
		b.WriteString(style(color, sgrDim, line))
	}
	return b.String()
}

// renderExtension 渲染扩展片段的身份与版本摘要。
func renderExtension(color bool, seg message.ExtensionSegment) string {
	detail := fmt.Sprintf("%s/%s@v%d", sanitizeInline(seg.AdapterID), sanitizeInline(seg.Name), seg.Version)
	return renderMediaBadge(color, "Extension", detail)
}

// renderButtonRows 按原 Rows 结构横向排布按钮并在超过列宽时折行，同时返回顺序编号的回调按钮。
func renderButtonRows(color bool, maxWidth int, rows [][]message.Button) ([]string, []message.Button) {
	var lines []string
	var callbacks []message.Button
	var urlNotes []string
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		var currentLine strings.Builder
		currentWidth := 0
		for _, button := range row {
			label := sanitizeInline(button.Label)
			var rendered string
			var plainWidth int
			if button.URL != "" {
				raw := "[" + label + " ↗]"
				plainWidth = displayWidth(raw)
				rendered = style(color, sgrDim, "[") + style(color, sgrBlue, label) + " " + style(color, sgrDim, "↗]")
				urlNotes = append(urlNotes, style(color, sgrDim, label+" → "+sanitizeInline(button.URL)))
			} else {
				callbacks = append(callbacks, button)
				num := "#" + strconv.Itoa(len(callbacks))
				raw := "[" + num + " " + label + "]"
				plainWidth = displayWidth(raw)
				rendered = style(color, sgrDim, "[") + style(color, sgrBold+sgrCyan, num) + " " + label + style(color, sgrDim, "]")
			}

			sepWidth := 0
			if currentWidth > 0 {
				sepWidth = 2
			}
			if currentWidth > 0 && currentWidth+sepWidth+plainWidth > maxWidth {
				lines = append(lines, currentLine.String())
				currentLine.Reset()
				currentWidth = 0
				sepWidth = 0
			}
			if sepWidth > 0 {
				currentLine.WriteString("  ")
				currentWidth += sepWidth
			}
			currentLine.WriteString(rendered)
			currentWidth += plainWidth
		}
		if currentLine.Len() > 0 {
			lines = append(lines, currentLine.String())
		}
	}
	lines = append(lines, urlNotes...)
	return lines, callbacks
}

// summarizeChain 生成单行摘要供引用预览和合并转发条目复用。
func summarizeChain(chain message.Chain) string {
	var parts []string
	for _, segment := range chain {
		switch s := segment.(type) {
		case message.TextSegment:
			if t := sanitizeInline(plainText(s)); t != "" {
				parts = append(parts, t)
			}
		case message.MentionSegment:
			name := sanitizeInline(s.Display)
			if name == "" {
				name = sanitizeInline(s.ExternalUserID)
			}
			if name != "" {
				parts = append(parts, "@"+strings.TrimPrefix(name, "@"))
			}
		case message.ImageSegment:
			parts = append(parts, "[image]"+captionSuffix(s.Caption, s.CaptionEntities))
		case message.VideoSegment:
			parts = append(parts, "[video]"+captionSuffix(s.Caption, s.CaptionEntities))
		case message.VoiceSegment:
			parts = append(parts, "[voice]"+captionSuffix(s.Caption, s.CaptionEntities))
		case message.FileSegment:
			if name := sanitizeInline(s.Filename); name != "" {
				parts = append(parts, "[file: "+name+"]"+captionSuffix(s.Caption, s.CaptionEntities))
			} else {
				parts = append(parts, "[file]"+captionSuffix(s.Caption, s.CaptionEntities))
			}
		case message.ForwardSegment:
			parts = append(parts, "[forward]")
		case message.ExtensionSegment:
			parts = append(parts, "[extension]")
		}
	}
	return strings.Join(parts, " ")
}

// formatDuration 将媒体时长格式化为 m:ss。
func formatDuration(d time.Duration) string {
	total := int(d.Round(time.Second) / time.Second)
	if total < 0 {
		total = 0
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

// sanitizeText 净化消息正文中的控制字符和原始 ESC 序列，仅保留换行与制表符。
func sanitizeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '\r' && i+size < len(s) && s[i+size] == '\n' {
			i += size
			continue
		}
		b.WriteString(sanitizeRune(r))
		i += size
	}
	return b.String()
}

// sanitizeInline 净化单行标签或元信息字段，将换行、制表符和控制字符压为安全单行文本。
func sanitizeInline(s string) string {
	return collapseWhitespace(sanitizeText(s))
}

// sanitizeRune 保留可打印字符、换行和制表符，将 ESC 及其他控制字符转义为可见形式。
func sanitizeRune(r rune) string {
	switch r {
	case '\n', '\t':
		return string(r)
	case '\x1b':
		return "^["
	}
	if unicode.IsPrint(r) {
		return string(r)
	}
	q := strconv.QuoteRune(r)
	return q[1 : len(q)-1]
}

// collapseWhitespace 将任意空白序列折叠为单个空格并去除首尾空白。
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// displayWidth 估算字符串在等宽终端中的显示列宽，正确计入常见 CJK 宽字符与零宽组合字符。
func displayWidth(s string) int {
	width := 0
	for _, r := range s {
		switch {
		case r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r):
		case isWideRune(r):
			width += 2
		default:
			width++
		}
	}
	return width
}

// isWideRune 判断常见东亚宽字符、全角标点与 Emoji 区间。
func isWideRune(r rune) bool {
	return r >= 0x1100 && (r <= 0x115f ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) ||
		(r >= 0x20000 && r <= 0x3fffd))
}
