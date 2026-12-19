package cli

import (
	"fmt"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/adapter"
)

func Completion(shell string) (string, error) {
	src, err := completionSource(shell)
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(src, oldToolIDs, strings.Join(adapter.KnownIDs(), " ")), nil
}

func completionSource(shell string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(shell)) {
	case "bash":
		return bashCompletion, nil
	case "zsh":
		return zshCompletion, nil
	case "fish":
		return fishCompletion, nil
	case "powershell", "pwsh":
		return powershellCompletion, nil
	case "":
		return "", usageError{msg: "completion requires a shell: bash, zsh, fish, powershell"}
	default:
		return "", usageError{msg: fmt.Sprintf("unknown shell %q (bash, zsh, fish, powershell)", shell)}
	}
}

// oldToolIDs is the static list baked into the completion scripts.
// Completion() rewrites it from adapter.Catalog so a new tool is not
// forgotten in four shells.
const oldToolIDs = "claude kimi grok minimax openclaw codex opencode cursor trae"

const bashCompletion = `# bash completion for wheretoken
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
`

const zshCompletion = `#compdef wheretoken
_wheretoken() {
  local cmd w
  for w in $words; do
    case $w in
      serve|scan|collect|sources|doctor|rebuild|update|upgrade|uninstall|community|pricing|login|logout|sync|corrections|completion|card|profile|cursor|help|version) cmd=$w ;;
    esac
  done
  case $cmd in
    scan)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--json[observatory JSON]' \
        '--ascii[ASCII box drawing]' \
        '--no-color[disable ANSI]' \
        '--offline[skip Cursor/Trae account APIs]' \
        '--home[fake home]:dir:_files -/'
      ;;
    serve)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--offline[skip Cursor/Trae account APIs and community upload]' \
        '--no-community[this run: no community upload]' \
        '--home[fake home]:dir:_files -/' \
        '--port[serve port]:port:'
      ;;
    sources)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--offline[skip Cursor/Trae account APIs]' \
        '--home[fake home]:dir:_files -/'
      ;;
    collect)
      _arguments '--json[structured health]' '--home[fixture home]:home:_directories' '1:action:(status on off once)'
      ;;
    doctor)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--offline[skip Cursor/Trae account APIs]' \
        '--no-community[this run: treat Community Rank as off]' \
        '--home[fake home]:dir:_files -/'
      ;;
    rebuild)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--json[JSON on stdout]' \
        '--today[only today]' \
        '--since[last N days]:since:(7d 30d)' \
        '--from[start date]:from:' \
        '--to[end date]:to:' \
        '--ascii[ASCII box drawing]' \
        '--no-color[disable ANSI]' \
        '--offline[skip Cursor/Trae account APIs]' \
        '--rank[community rank period]:rank:(today all)' \
        '--no-community[do not upload or fetch community rank]' \
        '--tool[tool id]:tool:(claude kimi grok minimax openclaw codex opencode cursor trae)' \
        '--home[fake home]:dir:_files -/'
      ;;
    community)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--offline[skip Cursor/Trae account APIs]' \
        '--home[fake home]:dir:_files -/' \
        '--port[rank server port]:port:' \
        '1:action:(status on off serve)'
      ;;
    cursor)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--home[fake home]:dir:_files -/' \
        '--from[inclusive UTC start for backfill]:date:' \
        '--to[inclusive UTC end for backfill]:date:' \
        '--json[JSON output]' \
        '1:action:(status connect disconnect browser collect watch check import backfill)'
      ;;
    corrections)
      _arguments -s '1:action:(undo)' '2:correction id:' '--home[fake home]:dir:_files -/' '--help[help]'
      ;;
    sync)
      _arguments -s '1:action:(reconcile)' '--dry-run[preview history changes]' '--apply[apply reviewed plan]:plan id:' '--undo[revert reviewed plan]:plan id:' '--home[fake home]:dir:_files -/' '--quiet[no progress]' '--help[help]'
      ;;
    update|upgrade|uninstall)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]'
      ;;
    completion)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '1:shell:(bash zsh fish powershell)'
      ;;
    card)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-V --version)'{-V,--version}'[version]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--offline[skip Cursor/Trae account APIs]' \
        '--home[fake home]:dir:_files -/' \
        '1:svg:_files -g "*.svg"'
      ;;
    profile)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--offline[skip Cursor/Trae account APIs]' \
        '--home[fake home]:dir:_files -/' \
        '--include-models[export model breakdown]' \
        '--include-cost[export API list-price equivalent]' \
        '--public-palette[public profile palette]:palette:(cobalt magenta newsprint)' \
        '--production[fail incomplete cloud token coverage]' \
        '--allow-partial[allow a production snapshot with partial coverage]' \
        '1:action:(build validate palette publish refresh)' \
        '2:refresh:(status on off watch)' \
        '--dry-run[show the two-repository publish plan]' \
        '--yes[push the approved publish]' \
        '--product[product repository owner/name]' \
        '--profile-repo[GitHub profile repository owner/name]' \
        '--pages[https profile pages URL]' \
        '--checkout[local whereToken checkout]' \
        '2:palette:(cobalt magenta newsprint)' \
        '2:path:_files'
      ;;
    pricing)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--json[price card as JSON]' \
        '--usage[your usage priced by the card]' \
        '--ascii[ASCII box drawing]' \
        '--no-color[disable ANSI]' \
        '--vendor[vendor id]:vendor:(anthropic moonshot openai minimax google deepseek doubao zhipu alibaba xai unknown)' \
        '--model[model id]:model:' \
        '--width[table width]:cols:'
      ;;
    *)
      _arguments -s \
        '(-h --help)'{-h,--help}'[help]' \
        '(-V --version)'{-V,--version}'[version]' \
        '--explain[explain token totals]' \
        '--json[JSON on stdout]' \
        '--today[only today]' \
        '--since[last N days]:since:(7d 30d)' \
        '--from[start date]:from:' \
        '--to[end date]:to:' \
        '--ascii[ASCII box drawing]' \
        '--no-color[disable ANSI]' \
        '(-q --quiet)'{-q,--quiet}'[no progress on stderr]' \
        '--offline[skip Cursor/Trae account APIs]' \
        '--rank[community rank period]:rank:(today all)' \
        '--no-community[do not upload or fetch community rank]' \
        '--tool[tool id]:tool:(claude kimi grok minimax openclaw codex opencode cursor trae)' \
        '--vendor[vendor id]:vendor:(anthropic moonshot openai minimax google deepseek doubao zhipu alibaba xai unknown)' \
        '--model[model id]:model:' \
        '--claude[slice Claude Code]' \
        '--kimi[slice Kimi Code]' \
        '--grok[slice Grok]' \
        '--minimax[slice MiniMax Agent]' \
        '--openclaw[slice OpenClaw]' \
        '--codex[slice Codex]' \
        '--opencode[slice OpenCode]' \
        '--cursor[slice Cursor]' \
        '--trae[slice Trae]' \
        '--home[fake home]:dir:_files -/' \
        '--no-sync[skip initial hosted sync after login]' \
        '--port[serve port]:port:' \
        '--width[table width]:cols:' \
        '1:command:(serve scan collect sources doctor rebuild update uninstall community pricing login logout sync corrections completion card profile cursor help version)'
      ;;
  esac
}
_wheretoken "$@"
`

const fishCompletion = `complete -c wheretoken -f
complete -c wheretoken -n "__fish_use_subcommand" -a "serve scan collect sources doctor rebuild update uninstall community pricing login logout sync corrections completion card profile cursor help version"
complete -c wheretoken -l help -s h
complete -c wheretoken -l version -s V
complete -c wheretoken -l json
complete -c wheretoken -l explain
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor pricing completion card" -l today
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor pricing completion card" -l since -r -a "7d 30d"
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor pricing completion card" -l from -r
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor pricing completion card" -l to -r
complete -c wheretoken -l ascii
complete -c wheretoken -l no-color
complete -c wheretoken -l quiet -s q
complete -c wheretoken -l offline
complete -c wheretoken -n "__fish_seen_subcommand_from login" -l no-sync
complete -c wheretoken -n "__fish_seen_subcommand_from corrections" -a undo
complete -c wheretoken -n "__fish_seen_subcommand_from sync" -a reconcile
complete -c wheretoken -n "__fish_seen_subcommand_from reconcile" -l dry-run
complete -c wheretoken -n "__fish_seen_subcommand_from reconcile" -l apply -r
complete -c wheretoken -n "__fish_seen_subcommand_from reconcile" -l undo -r
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor pricing completion card" -l tool -r -a "claude kimi grok minimax openclaw codex opencode cursor trae"
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor completion card" -l vendor -r -a "anthropic moonshot openai minimax google deepseek doubao zhipu alibaba xai unknown"
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor completion card" -l model -r
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor completion card" -l claude -l kimi -l grok -l minimax -l openclaw -l codex -l opencode -l cursor -l trae
complete -c wheretoken -l home -r -F
complete -c wheretoken -n "not __fish_seen_subcommand_from scan sources doctor pricing completion card" -l port -r
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor completion card" -l width -r
complete -c wheretoken -n "not __fish_seen_subcommand_from scan serve sources doctor community pricing completion card" -l rank -r -a "today all"
complete -c wheretoken -n "not __fish_seen_subcommand_from scan sources community pricing completion card" -l no-community
complete -c wheretoken -n "__fish_seen_subcommand_from community" -a "status on off serve"
complete -c wheretoken -n "__fish_seen_subcommand_from collect" -a "status on off once"
complete -c wheretoken -n "__fish_seen_subcommand_from cursor" -a "status connect disconnect browser collect watch check import backfill"
complete -c wheretoken -n "__fish_seen_subcommand_from completion" -a "bash zsh fish powershell"
complete -c wheretoken -n "__fish_seen_subcommand_from pricing" -l usage
complete -c wheretoken -n "__fish_seen_subcommand_from card" -k -a "(__fish_complete_suffix svg)"
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l include-models
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l include-cost
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l public-palette -r -a "cobalt magenta newsprint"
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l production
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l allow-partial
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l dry-run
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l yes
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l product -r
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l profile-repo -r
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l pages -r
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -l checkout -r
complete -c wheretoken -n "__fish_seen_subcommand_from profile" -a "build validate palette publish refresh cobalt magenta newsprint"
complete -c wheretoken -n "__fish_seen_subcommand_from refresh" -a "status on off watch"
`

const powershellCompletion = `Register-ArgumentCompleter -Native -CommandName wheretoken -ScriptBlock {
  param($wordToComplete, $commandAst)
  $cmd = ''
  foreach ($el in @($commandAst.CommandElements)) {
    $t = [string]$el
    switch ($t) {
      'serve' { $cmd = $t }
      'scan' { $cmd = $t }
      'collect' { $cmd = $t }
      'sources' { $cmd = $t }
      'doctor' { $cmd = $t }
      'rebuild' { $cmd = $t }
      'update' { $cmd = $t }
      'upgrade' { $cmd = $t }
      'uninstall' { $cmd = $t }
      'community' { $cmd = $t }
      'cursor' { $cmd = $t }
      'pricing' { $cmd = $t }
      'login' { $cmd = $t }
      'logout' { $cmd = $t }
      'sync' { $cmd = $t }
      'corrections' { $cmd = $t }
      'completion' { $cmd = $t }
      'card' { $cmd = $t }
      'profile' { $cmd = $t }
      'help' { $cmd = $t }
      'version' { $cmd = $t }
    }
  }
  $cmds = switch ($cmd) {
    'scan' { @('--json','--quiet','--offline','--home','--ascii','--no-color','--help') }
    'serve' { @('--port','--offline','--quiet','--home','--help','--ascii','--no-color','--no-community') }
    'sources' { @('--quiet','--offline','--home','--help','--ascii','--no-color') }
    'doctor' { @('--quiet','--offline','--home','--help','--ascii','--no-color','--no-community') }
    'rebuild' { @('--json','--today','--since','--from','--to','--ascii','--no-color','--quiet','--offline','--rank','--no-community','--tool','--vendor','--model','--home','--width','--help') }
    'update' { @('--quiet','--help') }
    'upgrade' { @('--quiet','--help') }
    'uninstall' { @('--quiet','--help') }
    'community' { @('status','on','off','serve','--port','--offline','--quiet','--home','--help') }
    'collect' { @('status','on','off','once','--json','--home','--help') }
    'cursor' { @('status','connect','disconnect','browser','collect','watch','check','import','backfill','--from','--to','--json','--quiet','--home','--help') }
    'pricing' { @('--vendor','--model','--json','--usage','--width','--ascii','--no-color','--quiet','--help') }
    'completion' { @('bash','zsh','fish','powershell','--quiet','--help') }
    'card' { @('--quiet','--offline','--home','--help','--version') }
    'profile' { @('build','validate','palette','publish','refresh','status','on','off','watch','cobalt','magenta','newsprint','--include-models','--include-cost','--public-palette','--production','--allow-partial','--quiet','--offline','--home','--help') }
    'corrections' { @('undo','--offline','--home','--help') }
    'sync' { @('reconcile','--dry-run','--apply','--undo','--quiet','--home','--help') }
    'login' { @('--no-sync','--quiet','--offline','--home','--help') }
    default { @('serve','scan','collect','sources','doctor','rebuild','update','uninstall','community','pricing','login','logout','sync','corrections','completion','card','profile','cursor','help','version','--help','--version','--json','--explain','--today','--since','--from','--to','--ascii','--no-color','--quiet','--offline','--rank','--no-community','--tool','--vendor','--model','--claude','--kimi','--grok','--minimax','--openclaw','--codex','--opencode','--cursor','--trae','--home','--port','--width') }
  }
  $cmds | Where-Object { $_ -like "$wordToComplete*" } | ForEach-Object {
    [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterName', $_)
  }
}
`
