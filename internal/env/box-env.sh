#!/bin/sh
# Put here by box. (This line marks the file as box's own to replace.)
# The variables box brought for this session, for the programs that need them.
#
#   eval "$(box-env --hook)"       in ~/.bashrc or ~/.zshrc: every shell has
#                                  them while a session is open, and drops
#                                  them at its next prompt after it ends
#   box-env PROGRAM [ARGUMENT...]  only that program gets them
#   box-env                        prints them
#
# Without a session of box there are none, and the program runs as it is.
vars=$HOME/.local/state/box/env

if [ $# -eq 0 ]; then
  if [ -r "$vars" ]; then cat "$vars"; fi
  exit 0
fi

if [ "$1" != --hook ]; then
  if [ -r "$vars" ]; then . "$vars"; fi
  exec "$@"
fi

# What follows is read by bash or zsh. Before each prompt the shell looks at
# the file: a new one is loaded, and when it is gone the names it gave are
# unset. The file's first line lists those names.
cat <<'BOX_HOOK'
_box_env() {
  local _box_rc=$? _box_file="$HOME/.local/state/box/env" _box_now="" _box_line="" _box_name
  if [ -r "$_box_file" ]; then
    _box_now=$(readlink "$_box_file" 2>/dev/null)
    [ -n "$_box_now" ] || _box_now=file
  fi
  if [ "$_box_now" != "${_box_env_seen-}" ]; then
    for _box_name in ${_box_env_names[@]+"${_box_env_names[@]}"}; do unset "$_box_name"; done
    _box_env_names=()
    if [ -n "$_box_now" ]; then
      IFS= read -r _box_line < "$_box_file" 2>/dev/null
      case $_box_line in "# box: "*) eval "_box_env_names=(${_box_line#\# box: })" ;; esac
      . "$_box_file" 2>/dev/null
    fi
    _box_env_seen=$_box_now
  fi
  return $_box_rc
}
if [ -n "${ZSH_VERSION-}" ]; then
  autoload -Uz add-zsh-hook && add-zsh-hook precmd _box_env
elif [ -n "${BASH_VERSION-}" ]; then
  case ";${PROMPT_COMMAND-};" in
    *";_box_env;"*) ;;
    *) PROMPT_COMMAND="_box_env${PROMPT_COMMAND:+;$PROMPT_COMMAND}" ;;
  esac
fi
_box_env
BOX_HOOK
