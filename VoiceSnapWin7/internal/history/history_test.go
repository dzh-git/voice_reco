package history

import "testing"

func TestHistoryNeverRetainsText(t *testing.T) {
	s := New()
	s.Add("私密识别内容 private transcript")
	s.SetRetentionDays(365)
	if len(s.GetAll()) != 0 || s.GetRetentionDays() != 0 {
		t.Fatal("recognition history must stay disabled")
	}
	s.ClearAll()
	s.Delete(0)
}
