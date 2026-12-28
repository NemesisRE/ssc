# ssc completion nushell
def "nu-complete ssc" [spans: list<string>] {
    let found = (^ssc internal-complete $"+($spans | last)" ...($spans | skip 1 | drop 1) | complete)
    let rows = ($found.stdout | lines | each { split row "\t" | {value: $in.0, description: ($in.1? | default "")} })
    if ($rows | is-empty) { null } else { $rows | where value starts-with ($spans | last) }
}

@complete "nu-complete ssc"
export extern ssc [...args]
