// Package declaration holds metadata shared by typed SDK declarations and registration.
package declaration

import pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"

// Button associates an action name and schema version with its value type.
type Button[T any] struct {
	actionName string
	version    uint32
}

// NewButton binds the action's name and schema version.
func NewButton[T any](name string, version uint32) Button[T] {
	return Button[T]{actionName: name, version: version}
}

// Name returns the button action name.
func (d Button[T]) Name() string { return d.actionName }

// Version returns the button value's schema version.
func (d Button[T]) Version() uint32 { return d.version }

// Task associates a task name with its parameter type.
type Task[T any] struct{ taskName string }

// NewTask binds a task name to its parameter type.
func NewTask[T any](name string) Task[T] { return Task[T]{taskName: name} }

// Name returns the task name.
func (d Task[T]) Name() string { return d.taskName }

// Topic associates a full event name with its payload type.
type Topic[T any] struct{ eventName string }

// NewTopic binds a full event name to its payload type.
func NewTopic[T any](name string) Topic[T] { return Topic[T]{eventName: name} }

// Name returns the topic name.
func (d Topic[T]) Name() string { return d.eventName }

// Method associates an RPC target and encoding with its input and output types.
type Method[In, Out any] struct {
	target   string
	encoding pb.PayloadEncoding
}

// NewMethod binds an RPC target and encoding to the typed request and result.
func NewMethod[In, Out any](target string, encoding pb.PayloadEncoding) Method[In, Out] {
	return Method[In, Out]{target: target, encoding: encoding}
}

// Target returns the method's target.
func (d Method[In, Out]) Target() string { return d.target }

// Encoding returns the method's payload encoding.
func (d Method[In, Out]) Encoding() pb.PayloadEncoding { return d.encoding }

// Stream associates a target with its input, delta and output types.
type Stream[In, Delta, Out any] struct{ streamTarget string }

// NewStream binds a target to the typed streaming request, delta and result.
func NewStream[In, Delta, Out any](target string) Stream[In, Delta, Out] {
	return Stream[In, Delta, Out]{streamTarget: target}
}

// Target returns the stream's target.
func (d Stream[In, Delta, Out]) Target() string { return d.streamTarget }
