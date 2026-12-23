package wsscript

// removeFunc is emu_rm PATH: rm -rf that gives the owner back its access when a mode denies it. The first try costs
// nothing extra. Only PATH and its parent directory change mode, and a symlink is never followed. PATH is made absolute
// or "./" first, as BSD chmod takes no "--".
const removeFunc = `
emu_rm() {
  local p=$1 d
  case $p in /*) ;; *) p=./$p ;; esac
  if rm -rf -- "$p" 2>/dev/null; then return 0; fi
  d=$(dirname -- "$p")
  if [ ! -L "$d" ]; then chmod u+rwx "$d" || :; fi
  if [ -d "$p" ] && [ ! -L "$p" ]; then chmod -R u+rwX "$p" || :; fi
  rm -rf -- "$p"
}
`
