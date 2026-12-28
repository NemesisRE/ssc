# ssc completion bash
_ssc() {
  local line=${COMP_LINE:0:COMP_POINT} word="" before=() value rest
  read -ra before <<<"$line"
  if [[ $line != *[[:space:]] ]]; then
    word=${before[${#before[@]}-1]}
    unset "before[${#before[@]}-1]"
  fi
  # Bash replaces only the part behind the last @ or :, which is $2.
  local kept=${word%"$2"}
  COMPREPLY=()
  while IFS=$'\t' read -r value rest; do
    [[ $value == "$word"* ]] && COMPREPLY+=("${value#"$kept"}")
  done < <(ssc internal-complete "+$word" "${before[@]:1}" 2>/dev/null)
}
complete -o default -F _ssc ssc
