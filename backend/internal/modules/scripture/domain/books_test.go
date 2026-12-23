package domain

import "testing"

func TestBookIDFromNameUsesCanonical66BookOrder(t *testing.T) {
	tests := []struct {
		name string
		want BookID
	}{
		{name: "Бытие", want: 1},
		{name: "  ЕВАНГЕЛИЕ   ОТ   МАТФЕЯ ", want: 40},
		{name: "Иоанна", want: 43},
		{name: "1 Corinthians", want: 46},
		{name: "Откровение", want: 66},
		{name: "gen", want: 1},
	}
	for _, test := range tests {
		got, ok := BookIDFromName(test.name)
		if !ok || got != test.want {
			t.Errorf("BookIDFromName(%q) = %d, %v; want %d, true", test.name, got, ok, test.want)
		}
	}
	if _, ok := BookIDFromName("not a Bible book"); ok {
		t.Fatal("unknown book name was accepted")
	}
}

func TestIsSynodalTranslationMatchesLegacyDefaults(t *testing.T) {
	for _, value := range []string{"", "Синодальный перевод", "syn", "synodal", "русский синодальный"} {
		if !IsSynodalTranslation(value) {
			t.Errorf("IsSynodalTranslation(%q) = false", value)
		}
	}
	for _, value := range []string{"KJV", "NIV", "King James Version"} {
		if IsSynodalTranslation(value) {
			t.Errorf("IsSynodalTranslation(%q) = true", value)
		}
	}
}
