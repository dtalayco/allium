#!/usr/bin/env bash
# PreToolUse hook for Bash: keep agents from changing `main`.
#
# Only a human merges into main (see CLAUDE.md). This hook denies:
#   * `gh pr merge` when the pull request's base branch is main;
#   * `git push` when any destination ref is main (or with --all/--mirror,
#     or with no refspec while main is checked out).
# Everything else is allowed. It fails closed for `gh pr merge` when the
# base branch cannot be determined.
#
# Agents act through the human's GitHub account, so GitHub cannot tell
# them apart from the human; this hook is the enforcement point.

set -u
PROTECTED="main"

deny() {
  jq -n --arg r "$1" '{hookSpecificOutput: {hookEventName: "PreToolUse",
    permissionDecision: "deny", permissionDecisionReason: $r}}'
  exit 0
}

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# Split compound commands into segments on ; && || | and newlines.
segments=$(printf '%s\n' "$cmd" | sed -E 's/(\&\&|\|\||;|\|)/\n/g')

while IFS= read -r seg; do
  # shellcheck disable=SC2206
  read -r -a tok <<< "$seg"
  n=${#tok[@]}
  [ "$n" -eq 0 ] && continue

  # --- gh pr merge [<number>|<url>|<branch>] [flags] -------------------
  for ((i = 0; i + 2 < n; i++)); do
    if [ "${tok[i]}" = "gh" ] && [ "${tok[i+1]}" = "pr" ] && [ "${tok[i+2]}" = "merge" ]; then
      target=""
      for ((j = i + 3; j < n; j++)); do
        case "${tok[j]}" in
          -R|--repo|-t|--subject|-b|--body|-F|--body-file|-A|--author-email|--match-head-commit)
            j=$((j + 1)) ;;          # flag with a value
          -*) ;;                     # boolean flag
          *) target="${tok[j]}"; break ;;
        esac
      done
      # shellcheck disable=SC2086
      base=$(gh pr view $target --json baseRefName -q .baseRefName 2>/dev/null)
      if [ -z "$base" ]; then
        deny "guard-main: could not determine the base branch of the pull request; refusing to merge. Only a human merges into $PROTECTED."
      fi
      if [ "$base" = "$PROTECTED" ]; then
        deny "guard-main: this pull request targets $PROTECTED. Only a human merges into $PROTECTED (see CLAUDE.md)."
      fi
    fi
  done

  # --- git [opts] push [opts] [remote] [refspec...] ----------------------
  if [ "${tok[0]}" = "git" ]; then
    p=-1
    for ((i = 1; i < n; i++)); do
      if [ "${tok[i]}" = "push" ]; then p=$i; break; fi
    done
    [ "$p" -lt 0 ] && continue
    args=()
    for ((j = p + 1; j < n; j++)); do
      case "${tok[j]}" in
        --all|--mirror)
          deny "guard-main: git push ${tok[j]} could update $PROTECTED. Push branches by name." ;;
        -o|--push-option|--repo|--receive-pack|--exec) j=$((j + 1)) ;;
        -*) ;;
        *) args+=("${tok[j]}") ;;
      esac
    done
    if [ "${#args[@]}" -le 1 ]; then
      # No refspec: pushes the current branch.
      cur=$(git rev-parse --abbrev-ref HEAD 2>/dev/null)
      if [ "$cur" = "$PROTECTED" ]; then
        deny "guard-main: pushing with $PROTECTED checked out. Only a human updates $PROTECTED."
      fi
      continue
    fi
    for ref in "${args[@]:1}"; do
      ref=${ref#+}
      dst=${ref##*:}
      dst=${dst#refs/heads/}
      if [ "$dst" = "$PROTECTED" ]; then
        deny "guard-main: this push updates $PROTECTED. Only a human updates $PROTECTED (see CLAUDE.md)."
      fi
    done
  fi
done <<< "$segments"

exit 0
