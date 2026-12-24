// Command contributors brings the pictures in the README up to date: it asks
// GitHub who has commits on main and adds whoever is missing. It takes nobody
// out, so a person added by hand, for help that was not a commit, stays.
//
// Usage: go run ./hack/contributors   (or: make contributors)
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	repo  = "kingdonb/flux-retro"
	file  = "README.md"
	begin = "<!-- contributors:begin -->\n"
	end   = "<!-- contributors:end -->"
)

var (
	listed = regexp.MustCompile(`(?m)^<a href="https://github\.com/([^"/]+)">`)
	login  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
)

type user struct{ Login, Type string }

func main() {
	users, err := fetch("https://api.github.com/repos/" + repo + "/contributors")
	if err == nil {
		err = run(users)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "contributors:", err)
		os.Exit(1)
	}
}

func run(users []user) error {
	old, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	text, added, err := update(string(old), users)
	if err != nil {
		return err
	}
	if len(added) == 0 {
		fmt.Println("contributors: nobody new")
		return nil
	}
	fmt.Println("contributors: added", strings.Join(added, ", "))
	return os.WriteFile(file, []byte(text), 0o644)
}

// fetch reads every page of the list, which needs no token.
func fetch(url string) ([]user, error) {
	client := http.Client{Timeout: 30 * time.Second}
	var all []user
	for page := 1; ; page++ {
		res, err := client.Get(fmt.Sprintf("%s?per_page=100&page=%d", url, page))
		if err != nil {
			return nil, err
		}
		var users []user
		if res.StatusCode != http.StatusOK {
			err = fmt.Errorf("GitHub answered %s", res.Status)
		} else {
			err = json.NewDecoder(res.Body).Decode(&users)
		}
		_ = res.Body.Close()
		if err != nil {
			return nil, err
		}
		all = append(all, users...)
		if len(users) < 100 {
			return all, nil
		}
	}
}

// update adds a line for each person who has none. Lines that are there keep
// their order, new ones follow them, and the maintainer stays last.
func update(text string, users []user) (string, []string, error) {
	head, rest, ok := strings.Cut(text, begin)
	block, tail, ok2 := strings.Cut(rest, end)
	if !ok || !ok2 {
		return "", nil, fmt.Errorf("%s has no contributors:begin and contributors:end", file)
	}
	owner, _, _ := strings.Cut(repo, "/")
	seen := map[string]bool{strings.ToLower(owner): true}
	var lines, added []string
	last := picture(owner)
	for _, line := range strings.Split(strings.TrimSpace(block), "\n") {
		m := listed.FindStringSubmatch(line)
		if m != nil && strings.EqualFold(m[1], owner) {
			last = line
			continue
		}
		if m != nil {
			seen[strings.ToLower(m[1])] = true
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	for _, u := range users {
		if u.Type != "User" || !login.MatchString(u.Login) || seen[strings.ToLower(u.Login)] {
			continue
		}
		seen[strings.ToLower(u.Login)] = true
		lines = append(lines, picture(u.Login))
		added = append(added, "@"+u.Login)
	}
	lines = append(lines, last)
	return head + begin + strings.Join(lines, "\n") + "\n" + end + tail, added, nil
}

func picture(u string) string {
	return fmt.Sprintf(`<a href="https://github.com/%[1]s"><img src="https://github.com/%[1]s.png?size=160" width="80" height="80" alt="@%[1]s" title="@%[1]s"></a>`, u)
}
