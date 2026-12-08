package plugintest

import "github.com/AlonaBot/AlonaBot/plugintest/internal/llmagent"

// addLLM 仅在设置了模型回调时追加一个测试 Agent。
func (o *builder) addLLM() {
	if o.llmHandler != nil {
		p := llmagent.New()
		llmagent.Handle(p, o.llmHandler)
		o.plugins = append(o.plugins, p)
	}
}
