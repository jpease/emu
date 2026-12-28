// Package wsscript holds the Bash that runs inside an untrusted workspace: seed, sync, context, export, status,
// clean and size.
package wsscript

// cutFuncs handle a bundle whose history is cut (repo.CutRefs, #448, DECISIONS D-733).
//
// emu_cuts prints the commits bundle $1 is cut at, one a line.
//
// emu_join_cuts takes the objects of bundle $1 into the clone at the current directory and lists in .git/shallow each of
// its cuts whose parents the clone lacks. A cut whose parents are there stays joined to them.
const cutFuncs = `
emu_cuts() { git bundle list-heads "$1" | sed -n 's,^\([0-9a-f]*\) refs/emu/cut/.*,\1,p'; }
emu_join_cuts() {
  local cuts c p
  cuts=$(emu_cuts "$1")
  [ -n "$cuts" ] || return 0
  git bundle unbundle "$1" >/dev/null
  for c in $cuts; do
    for p in $(git cat-file commit "$c" | sed -n '/^$/q;s/^parent //p'); do
      if ! git cat-file -e "$p^{commit}" 2>/dev/null; then echo "$c" >> .git/shallow; break; fi
    done
  done
}
`

// The clone is built at /work/.seed and renamed to /work/repo as the last step, so /work/repo/.git exists
// only in a fully seeded workspace. An interrupted run leaves at most /work/.seed, which the next run discards.
// With $BASE (the policy's base key) the bundle also holds refs/heads/$BASE, written as refs/remotes/origin/$BASE
// once the remote is gone. A detached seed stays detached: clone checks out the base as a local branch when it
// points at the bundle's HEAD, so that branch is dropped again. The clone takes every tag of the bundle, and
// .git/emu-host-tags records them (hosttags.go). git clone refuses a bundle whose history is cut, so such a clone is
// made with git fetch, which takes it once .git/shallow lists the cuts. With $LFS_TAR the host's Git LFS objects of the
// seeded trees go into the clone (LFSApply) and git lfs checkout gives the files their content. The submodules the
// bundle carries are set up last (SubmoduleFuncs).
const SeedScript = `
set -e
` + cutFuncs + SubmoduleFuncs + `
rm -rf /work/.seed /work/repo
cuts=$(emu_cuts /in/seed.bundle)
if [ -z "$cuts" ]; then
  git clone -q ${BRANCH:+-b "$BRANCH"} /in/seed.bundle /work/.seed
  cd /work/.seed
else
  first=${cuts%%$'\n'*} format=sha1
  if [ ${#first} -eq 64 ]; then format=sha256; fi
  git init -q --object-format="$format" /work/.seed
  cd /work/.seed
  printf '%s\n' "$cuts" > .git/shallow
  git fetch -q --no-tags --no-write-fetch-head /in/seed.bundle "+${BRANCH:+refs/heads/}${BRANCH:-HEAD}:refs/emu/tip" '+refs/tags/*:refs/tags/*'
  if [ -n "$BRANCH" ]; then git checkout -q -B "$BRANCH" refs/emu/tip; else git checkout -q --detach refs/emu/tip; fi
  git update-ref -d refs/emu/tip
fi
if [ -n "$BASE" ] && [ -z "$BRANCH" ] && guessed=$(git symbolic-ref -q HEAD); then
  git checkout -q --detach
  git branch -q -D "${guessed#refs/heads/}"
fi
if [ -z "$cuts" ]; then git remote remove origin; fi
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
