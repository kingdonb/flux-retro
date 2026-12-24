package gitops

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/memory"
)

const (
	// proposalHistory is how many commits back a proposal may have started
	// from the branch it is for.
	proposalHistory = 100
	// proposalLimit is how many branches are read for one change.
	proposalLimit = 20
	// proposalTimeout bounds the search. A change never waits longer for it,
	// and never fails because of it.
	proposalTimeout = 15 * time.Second
)

// Proposal is a branch that proposes exactly the change being made (GIT-22).
type Proposal struct {
	Branch string `json:"branch"`
	SHA    string `json:"commit"`
	// Request is the pull or merge request opened from the branch, as its
	// host writes it (#98, !51), when the host publishes a ref for it.
	Request string `json:"request,omitempty"`
}

func (p Proposal) String() string {
	if p.Request == "" {
		return p.Branch
	}
	return p.Branch + " (" + p.Request + ")"
}

// fileChange is a file's content before and after.
type fileChange struct{ old, new []byte }

// proposal finds the branch whose only commit makes the same change to the
// same files, or nil. It asks Git and no host's API. Whatever goes wrong,
// the answer is nil: a proposal is a courtesy, and the change is made either
// way (GIT-23).
func (r *Repos) proposal(ctx context.Context, ref RepoRef, creds Credentials, c *clone, change map[string]fileChange) *Proposal {
	if len(change) == 0 {
		return nil
	}
	var candidates []*plumbing.Reference
	for _, rf := range c.refs {
		name := rf.Name()
		if name.IsBranch() && name.Short() != ref.Branch && rf.Hash().String() != c.head && r.proposes(name.Short()) {
			candidates = append(candidates, rf)
		}
	}
	if len(candidates) == 0 || len(candidates) > proposalLimit {
		return nil
	}
	auth, err := authFor(ref.URL, creds)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, proposalTimeout)
	defer cancel()

	store := memory.NewStorage()
	repo, err := git.Init(store, nil)
	if err != nil {
		return nil
	}
	remote, err := repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{ref.URL}})
	if err != nil {
		return nil
	}
	var specs []config.RefSpec
	for _, b := range append([]string{ref.Branch}, shortNames(candidates)...) {
		specs = append(specs, config.RefSpec("+refs/heads/"+b+":refs/heads/"+b))
	}
	if err := remote.FetchContext(ctx, &git.FetchOptions{
		RefSpecs: specs, Depth: proposalHistory, Auth: auth, CABundle: creds.CAFile, Tags: git.NoTags,
	}); err != nil {
		return nil
	}
	history := map[plumbing.Hash]bool{}
	for next := []plumbing.Hash{plumbing.NewHash(c.head)}; len(next) > 0; {
		h := next[0]
		next = next[1:]
		if history[h] {
			continue
		}
		commit, err := repo.CommitObject(h)
		if err != nil {
			continue // a shallow history ends here
		}
		history[h] = true
		next = append(next, commit.ParentHashes...)
	}
	for _, rf := range candidates {
		tip, err := repo.CommitObject(rf.Hash())
		// One commit on top of the branch: merging it brings nothing else in.
		if err != nil || len(tip.ParentHashes) != 1 || !history[tip.ParentHashes[0]] || history[tip.Hash] {
			continue
		}
		if !proposesExactly(tip, change) {
			continue
		}
		// The merge names this commit as a parent, so the clone needs it.
		obj, err := store.EncodedObject(plumbing.CommitObject, tip.Hash)
		if err != nil {
			return nil
		}
		if _, err := c.repo.Storer.SetEncodedObject(obj); err != nil {
			return nil
		}
		return &Proposal{Branch: rf.Name().Short(), SHA: tip.Hash.String(), Request: requestFor(c.refs, tip.Hash)}
	}
	return nil
}

// proposes reports whether a branch is one that may hold proposals.
func (r *Repos) proposes(branch string) bool {
	return slices.ContainsFunc(r.Proposals, func(prefix string) bool {
		return prefix != "" && strings.HasPrefix(branch, prefix)
	})
}

func shortNames(refs []*plumbing.Reference) []string {
	names := make([]string, len(refs))
	for i, rf := range refs {
		names[i] = rf.Name().Short()
	}
	return names
}

// proposesExactly reports whether a commit changes the same files as change,
// and in each takes out and puts in the same lines. The rest of a file may
// have moved on since. A line that a file has more than once does not say
// which one is meant, so it is no match.
func proposesExactly(tip *object.Commit, change map[string]fileChange) bool {
	parent, err := tip.Parent(0)
	if err != nil {
		return false
	}
	before, err := parent.Tree()
	if err != nil {
		return false
	}
	after, err := tip.Tree()
	if err != nil {
		return false
	}
	changes, err := before.Diff(after)
	if err != nil || len(changes) != len(change) {
		return false
	}
	for _, ch := range changes {
		want, ok := change[ch.To.Name]
		if !ok || ch.From.Name != ch.To.Name || ch.From.TreeEntry.Mode != ch.To.TreeEntry.Mode {
			return false
		}
		old, err := content(before, ch.From.Name)
		if err != nil {
			return false
		}
		new, err := content(after, ch.To.Name)
		if err != nil {
			return false
		}
		wantOut, wantIn, ok := edited(want.old, want.new)
		if !ok {
			return false
		}
		out, in, ok := edited(old, new)
		if !ok || !slices.Equal(out, wantOut) || !slices.Equal(in, wantIn) {
			return false
		}
	}
	return true
}

func content(tree *object.Tree, name string) ([]byte, error) {
	f, err := tree.File(name)
	if err != nil {
		return nil, err
	}
	rd, err := f.Reader()
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	return io.ReadAll(rd)
}

// edited returns the lines a change takes out and puts in. ok is false when
// it takes out nothing, or a line that stands in the file more than once.
func edited(old, new []byte) (out, in []string, ok bool) {
	count := map[string]int{}
	for _, l := range splitLines(old) {
		count[l]++
	}
	for _, d := range DiffLines(old, new) {
		if d.Op == "+" {
			in = append(in, d.Text)
			continue
		}
		if count[d.Text] > 1 {
			return nil, nil, false
		}
		out = append(out, d.Text)
	}
	return out, in, len(out) > 0
}

// requestFor names the pull or merge request whose head is a commit. GitHub,
// Gitea and Forgejo publish refs/pull/N/head; GitLab publishes
// refs/merge-requests/N/head. The newest wins.
func requestFor(refs []*plumbing.Reference, head plumbing.Hash) string {
	best, name := 0, ""
	for _, rf := range refs {
		if rf.Hash() != head {
			continue
		}
		for prefix, mark := range map[string]string{"refs/pull/": "#", "refs/merge-requests/": "!"} {
			rest, ok := strings.CutPrefix(rf.Name().String(), prefix)
			if !ok {
				continue
			}
			num, ok := strings.CutSuffix(rest, "/head")
			if n, err := strconv.Atoi(num); ok && err == nil && n > best {
				best, name = n, fmt.Sprintf("%s%d", mark, n)
			}
		}
	}
	return name
}
