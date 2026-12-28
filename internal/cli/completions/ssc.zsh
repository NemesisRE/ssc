#compdef ssc
# ssc completion zsh
_ssc() {
  local line
  local -a items
  for line in "${(@f)$(ssc internal-complete "+${(Q)PREFIX}" "${(@Q)words[2,CURRENT-1]}" 2>/dev/null)}"; do
    [[ -n $line ]] && items+=("${${line%%$'\t'*}//:/\\:}:${line#*$'\t'}")
  done
  if (( $#items )); then
    _describe -t ssc ssc items
  else
    _files
  fi
}
if [[ $funcstack[1] == _ssc ]]; then
  _ssc "$@"
else
  compdef _ssc ssc
fi
