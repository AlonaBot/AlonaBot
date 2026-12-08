package dbhook

// ConfigView holds the deferred resolver copied with a configuration view.
type ConfigView[T any] struct{ resolve func() T }

// configView returns the view shared by configuration binding and lookup.
func (s *ConfigView[T]) configView() *ConfigView[T] { return s }

type configOwner[T any] interface{ configView() *ConfigView[T] }

// BindConfig sets the resolver called when this view is read.
func BindConfig[T any](v configOwner[T], resolve func() T) { v.configView().resolve = resolve }

// ResolveConfig returns the resolved view and whether a resolver was bound.
func ResolveConfig[T any](v configOwner[T]) (T, bool) {
	if resolve := v.configView().resolve; resolve != nil {
		return resolve(), true
	}
	var zero T
	return zero, false
}
