# ssc completion powershell
Register-ArgumentCompleter -Native -CommandName ssc -ScriptBlock {
  param($wordToComplete, $commandAst, $cursorPosition)
  $before = @($commandAst.CommandElements | Select-Object -Skip 1 |
      Where-Object { $_.Extent.EndOffset -lt $cursorPosition } | ForEach-Object { $_.ToString() })
  $encoding = [Console]::OutputEncoding
  try {
    [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
    $found = @(& ssc internal-complete "+$wordToComplete" @before 2>$null)
  } finally {
    [Console]::OutputEncoding = $encoding
  }
  foreach ($line in $found) {
    $value, $text = $line -split "`t", 2
    if ($value.StartsWith($wordToComplete, [StringComparison]::OrdinalIgnoreCase)) {
      if (-not $text) { $text = $value }
      [Management.Automation.CompletionResult]::new($value, $value, 'ParameterValue', $text)
    }
  }
}
