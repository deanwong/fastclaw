package api

type EntryHandler[T any] interface {
	Handle(item T) error
	Flush() error
	Close() error
}
