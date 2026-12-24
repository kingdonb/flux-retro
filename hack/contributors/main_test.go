package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func names(text string) (out []string) {
	for _, m := range listed.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestUpdate(t *testing.T) {
	text := "before\n" + begin + picture("By-Hand") + "\n" + picture("kingdonb") + "\n" + end + "\nafter\n"
	users := []user{{"kingdonb", "User"}, {"by-hand", "User"}, {"renovate[bot]", "Bot"}, {"new-one", "User"}, {`x"><script>`, "User"}}
	got, added, err := update(text, users)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"By-Hand", "new-one", "kingdonb"}; !slices.Equal(names(got), want) {
		t.Errorf("listed %v, want %v", names(got), want)
	}
	if !slices.Equal(added, []string{"@new-one"}) {
		t.Errorf("added %v", added)
	}
	if !strings.HasPrefix(got, "before\n") || !strings.HasSuffix(got, "\nafter\n") {
		t.Errorf("text around the list changed: %q", got)
	}
	if again, added, _ := update(got, users); again != got || len(added) != 0 {
		t.Errorf("a second run changed something: %v", added)
	}
	if _, _, err := update("no markers", users); err == nil {
		t.Error("a file without the markers was accepted")
	}
}

// The README has to keep the form the command reads and writes.
func TestREADME(t *testing.T) {
	b, err := os.ReadFile("../../" + file)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := update(string(b), nil); err != nil || got != string(b) {
		t.Errorf("the list in the README is not as the command writes it (%v): run make contributors", err)
	}
}
