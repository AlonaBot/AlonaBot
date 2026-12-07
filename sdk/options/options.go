// Package options defines the fixed query and result page for configuration choices.
package options

// Query searches for options. Non-empty Values select stored values and bypass Search, Filter and Locale.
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
