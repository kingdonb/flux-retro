# One proposal, two ways to accept it

Something in your repository may already propose updates as pull requests: an
`ImageUpdateAutomation` that pushes to a branch of its own, Renovate, or
Dependabot. You can merge such a pull request at the Git host. You can also
release the same update from the flux-retro dashboard, and the pull request is
then merged too.

There is nothing to set up. When you update a tag, flux-retro looks for a
branch that proposes exactly that change. If there is one, the confirmation
says so before you commit:

> review/podinfo (#98) proposes exactly this change. The commit merges it.

The commit has that branch as its second parent. That is what a merge is in
Git, so the host sees that the branch has been merged and closes the pull
request itself. The commit message names what it accepted:

```
flux-retro: update apps/podinfo app to 6.7.1

Accepts: review/podinfo (#98)
Requested-by: Jane <jane@example.com>
```

## What it needs

Git, and the credentials flux-retro already commits with. It calls no API of a
Git host, needs no token for one, and depends on no workflow. The number of
the request is shown where the host publishes it as a Git ref, as GitHub,
GitLab, Gitea and Forgejo do. Without one, the branch is named alone.

If nothing in your repository makes proposals, flux-retro commits as it
always has.

## Which branches count

Those whose names start with `review/`, `renovate/` or `dependabot/`. The
chart value `proposalBranches` changes the list, and an empty list turns this
off:

```yaml
proposalBranches:
  - flux-image-updates
  - renovate/
```

A branch is accepted only if it is one commit on top of the branch Flux
deploys from (it may have fallen behind since), and that commit changes the
same lines of the same files as your release, and nothing else. So a pull
request that updates three images is not accepted by releasing one of them;
release the three together and it is. A changelog edit or a second commit on
the branch also means it is left alone.

What gets committed is always the change flux-retro worked out and showed you,
never the files of the branch.

## When it does not merge

- The update is released all the same, as an ordinary commit. That includes a
  branch that must keep a linear history and so takes no merge commits.
- A pull request left open that way is closed or updated by whatever opened
  it, or by you.
- A branch whose rules require pull requests refuses flux-retro's commits,
  this one included. See
  [A branch that refuses commits](install.md#a-branch-that-refuses-commits).
- The branch is not deleted after the merge.
