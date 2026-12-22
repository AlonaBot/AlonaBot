package console

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const (
	// consoleAdapterID 标识本地控制台的适配器命名空间。
	consoleAdapterID = "console"
	// consoleComponentID 标识 Core 内置控制台组件的来源，不指向外部进程包。
	consoleComponentID = "alonabot-adapter-console"
	// consoleInstanceID 标识控制台注入的会话所绑定的固定实例。
	consoleInstanceID = "console"
	// consoleUserID 标识控制台输入在本地会话中的虚拟发起者。
	consoleUserID = "local"
	// consoleAccountID 标识本地控制台适配器代表的机器人账号。
	consoleAccountID = "bot"
)

type messageSummary struct {
	sender  string
	preview string
}

type consoleAdapter struct {
	input         io.Reader
	output        io.Writer
	outputFile    *os.File // 用于动态查询终端宽度；测试或非文件流可为 nil。
	terminal      bool     // stdout 为终端时启用排版与提示符。
	inputTerminal bool     // stdin 的终端回显自行换行；管道输入由读取方换行。
	vt            bool     // 终端支持 ANSI 行清除等控制序列。
	color         bool     // 终端支持色彩且未设置 NO_COLOR 时启用 ANSI 配色。
	mu            sync.Mutex
	current       *consoleInstance
	waiting       bool // 唯一 stdin 读取器正在等待下一行，跨实例重启保留。
	prompted      bool
	trailingBlank bool             // 上次输出末尾已带空行，避免连续块叠加双空行。
	now           func() time.Time // 为 nil 时使用 time.Now。
	widthOverride int              // 大于 0 时优先用作渲染列宽，供无终端测试使用。
}

// Registry 声明内置终端支持的格式。
func (*consoleAdapter) Registry() *adapter.Registry[*consoleInstance] {
	return adapter.NewRegistry[*consoleInstance](consoleAdapterID).
		Support(message.StandardMarkdown.Key(), adapter.FormatPolicy{}).
		Support(message.StandardQuote.Key(), adapter.FormatPolicy{}).
		Support(message.StandardButtons.Key(), adapter.FormatPolicy{})
}

// Start 为当前终端账号保存交付客户端，暂不读取标准输入。
// CLI 等全部组件激活后才读取输入。启动期限不会中断后续读取。
// Stop 会结束终端接收。
func (a *consoleAdapter) Start(ctx *adapter.Context) (*consoleInstance, error) {
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	instance := &consoleInstance{
		adapter: a,
		core:    ctx.Core,
		ctx:     lifetime,
		cancel:  cancel,
		history: make(map[string]messageSummary),
	}
	a.mu.Lock()
	a.current = instance
	a.mu.Unlock()
	return instance, nil
}

type consoleInstance struct {
	adapter  *consoleAdapter
	core     adapter.Core
	ctx      context.Context
	cancel   context.CancelFunc
	sequence uint64
	buttons  []message.Button
	origin   string
	history  map[string]messageSummary
	stopped  bool
}

// Account 返回终端机器人的固定账号。
func (*consoleInstance) Account() adapter.Account { return adapter.Account{ID: consoleAccountID} }

// SendChain 将整条消息写入 stdout，并返回递增的平台消息 ID。
func (i *consoleInstance) SendChain(_ context.Context, to string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	i.adapter.mu.Lock()
	defer i.adapter.mu.Unlock()
	i.sequence++
	return i.writeMessage(to, strconv.FormatUint(i.sequence, 10), chain, false)
}

// Edit 将编辑结果写为带标记的新段，并沿用原消息 ID。
func (i *consoleInstance) Edit(_ context.Context, to, platformMessageID string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	i.adapter.mu.Lock()
	defer i.adapter.mu.Unlock()
	return i.writeMessage(to, platformMessageID, chain, true)
}

// writeMessage 由持锁的发送与编辑入口调用，整段输出后才发布按钮快照与引用摘要。
func (i *consoleInstance) writeMessage(to, id string, chain message.Chain, edited bool) (*message.SendResult, *errcode.Error) {
	if i.stopped {
		return nil, errcode.FailedPrecondition.New("console instance has stopped")
	}

	// 1. 按当前输出目标决定纯文本或交互排版，并收集可回调按钮列表。
	var rendered string
	var callbacks []message.Button
	var hasButtons bool
	if i.adapter.terminal {
		rendered, callbacks, hasButtons = renderBotMessage(i.adapter.color, i.adapter.terminalWidth(), i.adapter.currentTime(), edited, chain, i.lookupQuote)
	} else {
		rendered, callbacks, hasButtons = renderPlainMessage(edited, chain)
	}

	// 2. 写出完整文本后再发布新按钮编号与引用缓存。写入失败时保留旧编号，也不返回成功回执。
	if err := i.adapter.writeBlock(rendered, i.adapter.terminal); err != nil {
		return nil, errcode.Internal.Errorf("write console message: %v", err)
	}
	if hasButtons || (edited && id == i.origin) {
		i.buttons = callbacks
		i.origin = id
	}
	if i.history != nil {
		i.history[id] = messageSummary{sender: consoleAccountID, preview: summarizeChain(chain)}
	}

	// 3. 用一条回执确认这次输出。它覆盖整条链，而不是每个终端文本片段。
	indexes := make([]uint32, len(chain))
	for n := range chain {
		indexes[n] = uint32(n)
	}
	return &message.SendResult{
		Status:                   message.SendAccepted,
		Session:                  to,
		PrimaryPlatformMessageID: id,
		PlatformMessageIDs:       []string{id},
		PartResults: []message.PartResult{{
			PartIndex:          0,
			SegmentIndexes:     indexes,
			Status:             message.PartAccepted,
			PlatformMessageIDs: []string{id},
		}},
	}, nil
}

// lookupQuote 按消息句柄查找当前控制台会话内已发送或接收的消息摘要；调用方持有 adapter.mu。
func (i *consoleInstance) lookupQuote(ref string) (messageSummary, bool) {
	if i.history == nil {
		return messageSummary{}, false
	}
	_, msgID, err := message.ParseRef(ref)
	if err != nil {
		return messageSummary{}, false
	}
	summary, ok := i.history[msgID]
	return summary, ok
}

// currentTime 返回用于时间戳展示的本地时间；调用方持有 mu。
func (a *consoleAdapter) currentTime() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// terminalWidth 返回当前用于排版的终端列宽；无法读取时回退默认宽度。
func (a *consoleAdapter) terminalWidth() int {
	if a.widthOverride > 0 {
		return a.widthOverride
	}
	if a.outputFile != nil {
		if width := TerminalWidth(a.outputFile); width > 0 {
			return width
		}
	}
	return defaultTerminalWidth
}

// promptText 返回当前交互提示符文本。
func (a *consoleAdapter) promptText() string {
	return renderPrompt(a.color)
}

// writeRaw 直接写入指定输出，不改动提示符状态；调用方持有 mu。
func (a *consoleAdapter) writeRaw(output io.Writer, text string) error {
	_, err := io.WriteString(output, text)
	return err
}

// writeBlock 输出块级消息，并在交互终端下维持块间单一空行；调用方持有 mu。
func (a *consoleAdapter) writeBlock(text string, spaced bool) error {
	return a.writeTo(a.output, text, spaced, spaced)
}

// writeTo 串行输出整条消息或日志，清掉空提示符并在 stdout 恢复提示符；调用方持有 mu。
func (a *consoleAdapter) writeTo(output io.Writer, text string, leadingSpace, trailingBlank bool) error {
	if a.prompted {
		clear := "\n"
		if a.vt {
			clear = "\r\x1b[2K"
		}
		if _, err := io.WriteString(a.output, clear); err != nil {
			return err
		}
		a.prompted = false
	}
	if leadingSpace && !a.trailingBlank {
		if _, err := io.WriteString(output, "\n"); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(output, text); err != nil {
		return err
	}
	a.trailingBlank = trailingBlank
	if a.waiting && a.terminal {
		if _, err := io.WriteString(a.output, a.promptText()); err != nil {
			return err
		}
		a.prompted = true
	}
	return nil
}

// readInput 在首次激活后启动一次，每行交给 Start 最近发布的实例。
func (a *consoleAdapter) readInput() error {
	reader := bufio.NewReader(a.input)
	for {
		// 1. 发布等待状态，使并发输出能正确恢复终端提示符。
		a.mu.Lock()
		a.waiting = true
		if a.terminal && !a.prompted {
			if _, err := io.WriteString(a.output, a.promptText()); err != nil {
				a.mu.Unlock()
				return err
			}
			a.prompted = true
		}
		a.mu.Unlock()

		// 2. 在锁外等待输入，让发送和实例替换在等键盘时继续工作。
		line, readErr := reader.ReadString('\n')

		// 3. 收起提示符并选取读取结束时的实例，避免投递给读取期间已替换的实例。
		a.mu.Lock()
		a.waiting = false
		var promptErr error
		if a.prompted && (!a.inputTerminal || errors.Is(readErr, io.EOF)) {
			_, promptErr = io.WriteString(a.output, "\n")
		}
		a.prompted = false
		a.trailingBlank = false
		instance := a.current
		a.mu.Unlock()
		if promptErr != nil {
			return promptErr
		}

		// 4. 先处理可能没有换行的最后一行，再结束或返回读取错误。
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line != "" {
			// 重启取消旧实例的在途交付时，读取器继续接收新实例的输入。
			if err := instance.deliver(line); err != nil && instance.ctx.Err() == nil {
				return err
			}
		}

		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("read console input: %w", readErr)
		}
	}
}

// deliver 将控制台输入提交为消息或按钮事件。无效按钮编号只提示，队列拒绝时返回错误。
func (i *consoleInstance) deliver(line string) error {
	i.adapter.mu.Lock()
	if i.stopped {
		i.adapter.mu.Unlock()
		return i.ctx.Err()
	}

	// 1. 持锁分配事件 ID，并用当前按钮快照或输入文字组装事件。
	i.sequence++
	id := "input-" + strconv.FormatUint(i.sequence, 10)
	event := &message.Event{
		ID:                id,
		Type:              "message.created",
		Source:            message.SourceAdapter,
		OccurredAt:        time.Now(),
		AdapterID:         consoleAdapterID,
		AdapterInstanceID: consoleInstanceID,
		AccountID:         consoleAccountID,
		Session:           message.SID(consoleInstanceID, message.ChatPrivate, consoleUserID, ""),
		ChatType:          message.ChatPrivate,
		Actor:             &message.Actor{ExternalUserID: consoleUserID, AdapterInstanceID: consoleInstanceID},
	}
	if strings.HasPrefix(line, "#") && len(line) > 1 && strings.Trim(line[1:], "0123456789") == "" {
		n, err := strconv.Atoi(line[1:])
		if err != nil || n < 1 || n > len(i.buttons) {
			notice := renderInvalidButton(i.adapter.terminal, i.adapter.color, line, len(i.buttons))
			err = i.adapter.writeBlock(notice, i.adapter.terminal)
			i.adapter.mu.Unlock()
			return err
		}
		event.Type = "button.clicked"
		event.Payload = &message.ButtonClickedPayload{
			Value:                   i.buttons[n-1].CoreToken,
			CallbackID:              id,
			OriginPlatformMessageID: i.origin,
		}
	} else {
		chain := message.Chain{message.Text(line)}
		event.Message = &message.PlatformMessage{PlatformMessageID: id, Chain: chain}
		event.Payload = &message.CreatedPayload{PlatformMessageID: id, Chain: chain, ToMe: true}
		if i.history != nil {
			i.history[id] = messageSummary{sender: "you", preview: collapseWhitespace(sanitizeText(line))}
		}
	}
	i.adapter.mu.Unlock()

	// 2. 在锁外提交事件，使终端输出和实例停止不必等待投递。
	accepted, err := i.core.Emit(i.ctx, event)
	if err != nil {
		return fmt.Errorf("deliver console event: %w", err)
	}
	if !accepted {
		return errors.New("console event not accepted: dispatch queue full")
	}
	return nil
}

// Stop 取消事件交付；进程持有的 stdin 随 CLI 退出释放。
func (i *consoleInstance) Stop(context.Context) error {
	i.adapter.mu.Lock()
	defer i.adapter.mu.Unlock()
	i.stopped = true
	i.cancel()
	return nil
}

// consoleLogWriter 接收日志 Handler 一次写出的完整记录，多行报错共用一个提示符。
type consoleLogWriter struct {
	console *consoleAdapter
	output  io.Writer
}

// Write 持控制台锁写入一条完整日志，并还原交互输入提示。
func (w consoleLogWriter) Write(p []byte) (int, error) {
	w.console.mu.Lock()
	defer w.console.mu.Unlock()
	if err := w.console.writeTo(w.output, string(p), false, false); err != nil {
		return 0, err
	}
	return len(p), nil
}

// SendText 发送终端支持的独立片段。
func (i *consoleInstance) SendText(ctx context.Context, to string, s message.TextSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendMention 发送终端支持的独立片段。
func (i *consoleInstance) SendMention(ctx context.Context, to string, s message.MentionSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendImage 发送终端支持的独立片段。
func (i *consoleInstance) SendImage(ctx context.Context, to string, s message.ImageSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendVideo 发送终端支持的独立片段。
func (i *consoleInstance) SendVideo(ctx context.Context, to string, s message.VideoSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendVoice 发送终端支持的独立片段。
func (i *consoleInstance) SendVoice(ctx context.Context, to string, s message.VoiceSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendFile 发送终端支持的独立片段。
func (i *consoleInstance) SendFile(ctx context.Context, to string, s message.FileSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendForward 发送终端支持的独立片段。
func (i *consoleInstance) SendForward(ctx context.Context, to string, s message.ForwardSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}
