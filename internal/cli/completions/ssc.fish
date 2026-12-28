# ssc completion fish
function __ssc_complete
    set -l word (commandline -ct)
    set -l before (commandline -opc)
    set -l found (ssc internal-complete "+$word" $before[2..-1] 2>/dev/null)
    if test (count $found) -gt 0
        printf '%s\n' $found
    else
        __fish_complete_path "$word"
    end
end
complete -c ssc -f -a '(__ssc_complete)'
