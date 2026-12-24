package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingdonb/flux-retro/internal/locate"
)

// proposed is the manifest with the tag that every proposal here is about.
var proposed = strings.Replace(manifest, "podinfo:6.5.0", "podinfo:6.7.1", 1)

func TestAcceptProposal(t *testing.T) {
	ctx := context.Background()
	const file = "apps/podinfo.yaml"
	release := Edit{Tag: &TagChange{Container: "app", Tag: "6.7.1"}}

	// start returns a remote, a writer that knows review branches, and the
	// first commit on main.
	start := func(t *testing.T) (*remote, *Writer, string) {
		r := newRemote(t, map[string]string{file: manifest, "other.txt": "one\n"})
		w := newWriter(t)
		w.Repos.Proposals = []string{"review/", "renovate/"}
		return r, w, r.Head().Hash.String()
	}
	apply := func(t *testing.T, r *remote, w *Writer, e Edit) Outcome {
		t.Helper()
		out, err := w.Apply(ctx, target(r), e, Commit{Subject: "update podinfo"})
		if err != nil || !out.Changed {
			t.Fatalf("out = %+v, err = %v", out, err)
		}
		return out
	}
	// ordinary checks for the commit made when there is nothing to accept.
	ordinary := func(t *testing.T, r *remote, out Outcome) {
		t.Helper()
		head := r.Head()
		if out.Accepts != nil || head.NumParents() != 1 || strings.Contains(head.Message, "Accepts:") {
			t.Fatalf("accepts = %v, parents = %v, message:\n%s", out.Accepts, head.ParentHashes, head.Message)
		}
		if got := r.File(file); got != proposed {
			t.Fatalf("remote file:\n%s", got)
		}
	}

	t.Run("GIT-22 the commit merges the proposal", func(t *testing.T) {
		r, w, base := start(t)
		tip := r.Propose("review/podinfo", "", map[string]string{file: proposed})
		r.SetRef("refs/pull/98/head", tip)

		plan, err := w.Check(ctx, target(r), release, "")
		if err != nil || plan.Accepts == nil || plan.Accepts.String() != "review/podinfo (#98)" {
			t.Fatalf("plan = %+v, err = %v", plan, err)
		}
		if r.Head().Hash.String() != base {
			t.Fatal("a check pushed something")
		}
		out := apply(t, r, w, release)
		head := r.Head()
		if len(head.ParentHashes) != 2 || head.ParentHashes[0].String() != base || head.ParentHashes[1].String() != tip {
			t.Fatalf("parents = %v, want %s and %s", head.ParentHashes, base, tip)
		}
		if out.Accepts == nil || out.Accepts.SHA != tip || !strings.Contains(head.Message, "\nAccepts: review/podinfo (#98)\n") {
			t.Fatalf("out = %+v, message:\n%s", out, head.Message)
		}
		if head.Committer.Name != bot.Name || r.File(file) != proposed {
			t.Fatalf("committer = %v, file:\n%s", head.Committer, r.File(file))
		}
		// Git itself agrees that the branch is merged, and the store is whole.
		for _, args := range [][]string{{"merge-base", "--is-ancestor", "review/podinfo", "main"}, {"fsck", "--full", "--strict"}} {
			if b, err := exec.Command("git", append([]string{"-C", r.Dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, b)
			}
		}
		// The next change goes on from the merge.
		apply(t, r, w, Edit{Tag: &TagChange{Container: "app", Tag: "6.8.0"}})
		if r.Head().NumParents() != 1 {
			t.Fatal("a second change merged something")
		}
	})
	t.Run("GIT-22 the branch may have moved on since", func(t *testing.T) {
		r, w, base := start(t)
		r.Push("two", map[string]string{"other.txt": "two\n"})
		r.Push("three", map[string]string{"other.txt": "three\n"})
		tip := r.Propose("renovate/podinfo-6.x", base, map[string]string{file: proposed})
		r.SetRef("refs/merge-requests/51/head", tip)
		out := apply(t, r, w, release)
		if out.Accepts == nil || out.Accepts.String() != "renovate/podinfo-6.x (!51)" || r.Head().NumParents() != 2 {
			t.Fatalf("out = %+v, parents = %v", out, r.Head().ParentHashes)
		}
		if got := r.File("other.txt"); got != "three\n" {
			t.Fatalf("the merge undid later work: %q", got)
		}
	})
	t.Run("GIT-22 a host without request refs", func(t *testing.T) {
		r, w, _ := start(t)
		r.Propose("review/podinfo", "", map[string]string{file: proposed})
		if out := apply(t, r, w, release); out.Accepts == nil || out.Accepts.String() != "review/podinfo" {
			t.Fatalf("out = %+v", out)
		}
	})

	t.Run("GIT-23 what is not exactly the change is left alone", func(t *testing.T) {
		for name, propose := range map[string]func(r *remote){
			"no branch": func(r *remote) {},
			"another tag": func(r *remote) {
				r.Propose("review/a", "", map[string]string{file: strings.Replace(manifest, "6.5.0", "6.7.0", 1)})
			},
			"another file too": func(r *remote) {
				r.Propose("review/a", "", map[string]string{file: proposed, "other.txt": "two\n"})
			},
			"another line too": func(r *remote) {
				r.Propose("review/a", "", map[string]string{file: proposed + "# more\n"})
			},
			"a new file": func(r *remote) {
				r.Propose("review/a", "", map[string]string{file: proposed, "new.txt": "x\n"})
			},
			"two commits": func(r *remote) {
				first := r.Propose("review/a", "", map[string]string{"other.txt": "two\n"})
				r.Propose("review/b", first, map[string]string{file: proposed})
			},
			"a branch of another name": func(r *remote) {
				r.Propose("feature/a", "", map[string]string{file: proposed})
			},
		} {
			t.Run(name, func(t *testing.T) {
				r, w, _ := start(t)
				propose(r)
				ordinary(t, r, apply(t, r, w, release))
			})
		}
	})
	t.Run("GIT-23 a line that stands twice does not say which is meant", func(t *testing.T) {
		twin := "---\n" + strings.Replace(manifest, "name: podinfo\n", "name: twin\n", 1)
		r := newRemote(t, map[string]string{file: manifest + twin})
		w := newWriter(t)
		w.Repos.Proposals = []string{"review/"}
		r.Propose("review/twin", "", map[string]string{file: manifest + strings.Replace(twin, "podinfo:6.5.0", "podinfo:6.7.1", 1)})
		if out := apply(t, r, w, release); out.Accepts != nil || r.Head().NumParents() != 1 {
			t.Fatalf("out = %+v", out)
		}
	})
	t.Run("GIT-23 off without prefixes", func(t *testing.T) {
		r, w, _ := start(t)
		w.Repos.Proposals = nil
		r.Propose("review/a", "", map[string]string{file: proposed})
		ordinary(t, r, apply(t, r, w, release))
	})
	t.Run("GIT-23 a branch that takes no merge gets the change", func(t *testing.T) {
		r, w, _ := start(t)
		r.Propose("review/a", "", map[string]string{file: proposed})
		hook := "#!/bin/sh\n[ -z \"$(git rev-list --merges \"$2..$3\")\" ] || { echo 'linear history required by a rule' >&2; exit 1; }\n"
		if err := os.MkdirAll(filepath.Join(r.Dir, "hooks"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(r.Dir, "hooks", "update"), []byte(hook), 0o755); err != nil {
			t.Fatal(err)
		}
		ordinary(t, r, apply(t, r, w, release))
	})
	t.Run("GIT-22 only new tags are looked for", func(t *testing.T) {
		r, w, _ := start(t)
		marked := strings.Replace(manifest, "podinfo:6.5.0", appMarker, 1)
		r.Propose("review/a", "", map[string]string{file: marked})
		tg := target(r)
		tg.Source = locate.Source{Path: "./apps"}
		out, err := w.Apply(ctx, tg, Edit{Markers: []MarkerChange{{Container: "app", Policy: "podinfo-app", Present: true}}}, Commit{Subject: "track"})
		if err != nil || !out.Changed || out.Accepts != nil || r.Head().NumParents() != 1 {
			t.Fatalf("out = %+v, err = %v", out, err)
		}
	})
}
