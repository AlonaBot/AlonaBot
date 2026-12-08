// Package options defines the fixed query and result page for configuration choices.
//
// See [Dynamic options].
//
// [Dynamic options]: https://alonabot.github.io/en/docs/reference/config-schema#dynamic-options
package options

// Query searches for options or retrieves options by their stored Values.
//
// When Values is nonempty, Core keeps only matching values from the result
// and applies the page limit. Built-in sources look up the values directly,
// skipping search and configured filters. Component sources still receive
// Search, Filter and Locale alongside Values.
type Query struct {
	Search string            `json:"search"`
	Filter map[string]string `json:"filter,omitempty"`
	Locale string            `json:"locale"`
	Limit  int               `json:"limit"`
	Values []string          `json:"values,omitempty"`
}

// Page returns a page of options and indicates whether more results are available.
type Page struct {
	Options []Option `json:"options"`
	More    bool     `json:"more"`
}

// Option supplies a stored value, display label and optional description.
type Option struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}
