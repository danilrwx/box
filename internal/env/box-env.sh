#!/bin/sh
# Put here by box. (This line marks the file as box's own to replace.)
# The variables box brought for this session, for the programs that need them.
#
#   eval "$(box-env --hook)"       in ~/.bashrc or ~/.zshrc: every shell has
#                                  them while a session is open, and has
#                                  dropped them by the next command after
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

# What follows is read by bash or zsh. Before each prompt and before each
# command the shell reads the file's first line, which names the session and
# its variables: a new session's file is loaded, and when the file is gone the
# names it gave are unset. Nothing is started for this, so it costs nothing.
cat <<'BOX_HOOK'
_box_env() {
  local _box_rc=$?
  _box_env_arg=${1-}
  local _box_file="$HOME/.local/state/box/env" _box_now="" _box_name
  if [ -r "$_box_file" ]; then IFS= read -r _box_now < "$_box_file" 2>/dev/null; fi
  if [ "$_box_now" != "${_box_env_seen-}" ]; then
    for _box_name in ${_box_env_names[@]+"${_box_env_names[@]}"}; do unset "$_box_name"; done
    _box_env_names=()
    case $_box_now in
      "# box: "*" "*)
        eval "_box_env_names=(${_box_now#\# box: * })"
        . "$_box_file" 2>/dev/null ;;
    esac
    _box_env_seen=$_box_now
  fi
  return $_box_rc
}
if [ -n "${ZSH_VERSION-}" ]; then
  autoload -Uz add-zsh-hook && add-zsh-hook precmd _box_env && add-zsh-hook preexec _box_env
elif [ -n "${BASH_VERSION-}" ]; then
  case ";${PROMPT_COMMAND-};" in
    *";_box_env;"*) ;;
    *) PROMPT_COMMAND="_box_env${PROMPT_COMMAND:+;$PROMPT_COMMAND}" ;;
  esac
  # Before a command too, unless something else already has that place: then
  # the first command after a session came or went still sees the old state.
  if [ -z "$(trap -p DEBUG)" ]; then trap '_box_env "$_"; : "$_box_env_arg"' DEBUG; fi
fi
_box_env
BOX_HOOK
