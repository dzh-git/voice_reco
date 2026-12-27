// Package history is an inert compatibility API: no retention and no IO.
package history

type Entry struct {
	Text      string `json:"text"`
	Timestamp int64  `json:"timestamp"`
}
type Store struct{}

func New() *Store                     { return &Store{} }
func (*Store) Add(_ string)           {}
func (*Store) GetAll() []Entry        { return []Entry{} }
func (*Store) Delete(_ int64)         {}
func (*Store) ClearAll()              {}
func (*Store) GetRetentionDays() int  { return 0 }
func (*Store) SetRetentionDays(_ int) {}
