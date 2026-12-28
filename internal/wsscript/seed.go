// Package wsscript holds the Bash that runs inside an untrusted workspace: seed, sync, context, export, status,
// clean and size.
package wsscript

// The clone is built at /work/.seed and renamed to /work/repo as the last step, so /work/repo/.git exists
// only in a fully seeded workspace. An interrupted run leaves at most /work/.seed, which the next run discards.
// With $BASE (the policy's base key) the bundle also holds refs/heads/$BASE, written as refs/remotes/origin/$BASE
// once the remote is gone. A detached seed stays detached: clone checks out the base as a local branch when it
// points at the bundle's HEAD, so that branch is dropped again. The clone takes every tag of the bundle, and
// .git/emu-host-tags records them (hosttags.go). With $LFS_TAR the host's Git LFS objects of the
// seeded trees go into the clone (LFSApply) and git lfs checkout gives the files their content. The submodules the
// bundle carries are set up last (SubmoduleFuncs).
const SeedScript = `
set -e
` + SubmoduleFuncs + `
rm -rf /work/.seed /work/repo
git clone -q ${BRANCH:+-b "$BRANCH"} /in/seed.bundle /work/.seed
cd /work/.seed
if [ -n "$BASE" ] && [ -z "$BRANCH" ] && guessed=$(git symbolic-ref -q HEAD); then
  git checkout -q --detach
  git branch -q -D "${guessed#refs/heads/}"
fi
git remote remove origin
if [ -n "$BASE" ]; then
  git fetch -q --no-tags --no-write-fetch-head /in/seed.bundle "+refs/heads/$BASE:refs/remotes/origin/$BASE"
fi
` + hostTagsList + ` > .git/emu-host-tags
git config user.name "$GIT_NAME"; git config user.email "$GIT_EMAIL"
git config commit.gpgsign false
` + LFSApply + `
if [ -n "$lfs" ]; then
  git lfs checkout || echo "emu: warning: git lfs checkout failed; some Git LFS files may be pointer text" >&2
fi
emu_bundled_submodules /in/seed.bundle "" 1 ${BASE:+"refs/remotes/origin/$BASE"}
mv /work/.seed /work/repo
`

const SeededProbe = "test -d /work/repo/.git"
