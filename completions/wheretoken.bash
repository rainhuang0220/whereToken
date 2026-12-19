# bash completion for wheretoken
_wheretoken() {
  local cur="${COMP_WORDS[COMP_CWORD]}"
  local cmd="" i
  for ((i=1; i<COMP_CWORD; i++)); do
    case "${COMP_WORDS[i]}" in
      serve|scan|collect|sources|doctor|rebuild|update|upgrade|uninstall|community|pricing|login|logout|sync|corrections|completion|card|profile|cursor|help|version) cmd="${COMP_WORDS[i]}" ;;
    esac
  done
  local opts
  case "$cmd" in
    scan) opts="--json --quiet -q --offline --home --ascii --no-color --help" ;;
    serve) opts="--port --offline --quiet -q --home --help --ascii --no-color --no-community" ;;
    sources) opts="--quiet -q --offline --home --help --ascii --no-color" ;;
    collect) opts="status on off once --json --home --help" ;;
    doctor) opts="--quiet -q --offline --home --help --ascii --no-color --no-community" ;;
    rebuild) opts="--json --today --since --from --to --ascii --no-color --quiet -q --offline --rank --no-community --tool --vendor --model --claude --kimi --grok --minimax --openclaw --codex --opencode --cursor --trae --home --width --help" ;;
    update|upgrade) opts="--quiet -q --help" ;;
    uninstall) opts="--quiet -q --help" ;;
    community) opts="status on off serve --port --offline --quiet -q --home --help" ;;
    cursor) opts="status connect disconnect browser collect watch check import backfill --from --to --json --quiet -q --home --help" ;;
    pricing) opts="--vendor --model --json --usage --width --ascii --no-color --quiet -q --help" ;;
    completion) opts="bash zsh fish powershell --quiet -q --help" ;;
    login) opts="--quiet -q --offline --home --help --no-sync" ;;
    corrections) opts="undo --offline --home --help" ;;
    sync) opts="reconcile --dry-run --apply --undo --quiet -q --offline --home --help" ;;
    logout) opts="--quiet -q --offline --home --help" ;;
    card) opts="--quiet -q --offline --home --help --version" ;;
    profile) opts="build validate palette publish refresh status on off watch cobalt magenta newsprint --include-models --include-cost --public-palette --production --allow-partial --dry-run --yes --product --profile-repo --pages --checkout --quiet -q --offline --home --help" ;;
    *) opts="serve scan collect sources doctor rebuild update uninstall community pricing login logout sync corrections completion card profile cursor help version --help --version --json --explain --today --since --from --to --ascii --no-color --quiet -q --offline --rank --no-community --tool --vendor --model --claude --kimi --grok --minimax --openclaw --codex --opencode --cursor --trae --home --port --width" ;;
  esac
  COMPREPLY=( $(compgen -W "${opts}" -- "${cur}") )
}
complete -F _wheretoken wheretoken
