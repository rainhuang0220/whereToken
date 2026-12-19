Register-ArgumentCompleter -Native -CommandName wheretoken -ScriptBlock {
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
