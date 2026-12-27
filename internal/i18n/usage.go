package i18n

// Usage is the help text of the command line.
const Usage = `ssc - SSH Session Console

Usage:
  ssc             open the interface
  ssc check       look for problems in your SSH config
  ssc list        print all hosts
  ssc ssh ...     run ssh and remember when you connected to which host
  ssc export-ansible < file
                  turn the output of "ansible-inventory --list" into a team list
  ssc version     print the version

Options:
  -F file         use this SSH config instead of ~/.ssh/config

The language follows your system. To change it, press , in the interface or set
language in ~/.config/ssc/config.yaml; SSC_LANG=de changes it for one call.
`
