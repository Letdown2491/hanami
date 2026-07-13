package dashboard

import (
	"net/http"
	"testing"
)

func names(items []fileItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Name
	}
	return out
}

func TestSortFileItems(t *testing.T) {
	base := []fileItem{
		{Name: "banana", bytes: 30, uploaded: 100, Copies: 1},
		{Name: "Apple", bytes: 10, uploaded: 300, Copies: 3},
		{Name: "cherry", bytes: 20, uploaded: 200, Copies: 2},
	}
	cp := func() []fileItem { return append([]fileItem(nil), base...) }

	nameAsc := cp()
	sortFileItems(nameAsc, "name", "asc")
	if got := names(nameAsc); got[0] != "Apple" || got[1] != "banana" || got[2] != "cherry" {
		t.Errorf("name asc = %v", got)
	}

	sizeDesc := cp()
	sortFileItems(sizeDesc, "size", "desc")
	if names(sizeDesc)[0] != "banana" { // 30 is largest
		t.Errorf("size desc first = %v", names(sizeDesc))
	}

	recentDesc := cp()
	sortFileItems(recentDesc, "recent", "desc")
	if names(recentDesc)[0] != "Apple" { // uploaded 300 newest
		t.Errorf("recent desc first = %v", names(recentDesc))
	}

	copiesAsc := cp()
	sortFileItems(copiesAsc, "copies", "asc")
	if names(copiesAsc)[0] != "banana" { // 1 copy fewest
		t.Errorf("copies asc first = %v", names(copiesAsc))
	}
}

func TestReadPrefsDefaultsAndCookie(t *testing.T) {
	// No cookie → defaults.
	r := &http.Request{Header: http.Header{}}
	p := readPrefs(r)
	if p.View != "icons" || p.Sort != "name" || p.Dir != "asc" {
		t.Errorf("defaults = %+v", p)
	}

	// A cookie overrides, invalid values are ignored.
	r2 := &http.Request{Header: http.Header{}}
	r2.AddCookie(&http.Cookie{Name: prefsCookie, Value: "view=list&sort=size&dir=desc"})
	p2 := readPrefs(r2)
	if p2.View != "list" || p2.Sort != "size" || p2.Dir != "desc" {
		t.Errorf("cookie prefs = %+v", p2)
	}

	r3 := &http.Request{Header: http.Header{}}
	r3.AddCookie(&http.Cookie{Name: prefsCookie, Value: "view=bogus&sort=nope&dir=x"})
	p3 := readPrefs(r3)
	if p3.View != "icons" || p3.Sort != "name" || p3.Dir != "asc" {
		t.Errorf("invalid cookie should fall back to defaults, got %+v", p3)
	}
}
