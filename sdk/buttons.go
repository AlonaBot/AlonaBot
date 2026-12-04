package sdk

import eventapi "github.com/AlonaBot/AlonaBot/sdk/event"

const buttonRoutePrefix = "button."

// buttonBuilder 将私有事件路由交给类型化按钮登记器。
func (r *pluginScope) buttonBuilder(name string, version uint32) (any, func(func(string) (any, error), func(*EventContext, any) error), func(func(string) (any, error), func(*ContinuationContext, any) error)) {
	b := r.on(buttonRoutePrefix+name, eventapi.ButtonClicked)
	b.route.actionID, b.route.actionVersion = name, version
	b.button = true
	set := func(decode func(string) (any, error), handle func(*EventContext, any) error) {
		b.plugin.checkRegistration()
		b.route.decodeButton = decode
		if handle != nil {
			b.route.handleButton = handle
		}
	}
	setContinuation := func(decode func(string) (any, error), handle func(*ContinuationContext, any) error) {
		b.plugin.checkRegistration()
		b.route.decodeButton = decode
		if handle != nil {
			b.route.handleContinuationButton = handle
		}
	}
	return b, set, setContinuation
}
