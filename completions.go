package main

import (
	"fmt"
)

const managerCommands = "setup install update check status versions rollback sessions gc completions adopt exec help"

func (i installation) completions(shell string) error {
	var script string
	switch shell {
	case "bash":
		script = `
_zmx_manager() {
    case "$COMP_CWORD:${COMP_WORDS[1]}" in
        1:*) COMPREPLY=($(compgen -W '%s' -- "${COMP_WORDS[COMP_CWORD]}")) ;;
        2:completions) COMPREPLY=($(compgen -W 'bash zsh fish' -- "${COMP_WORDS[COMP_CWORD]}")) ;;
        *) COMPREPLY=() ;;
    esac
}
complete -F _zmx_manager zmx-manager
`
	case "zsh":
		script = `
_zmx_manager() {
    _arguments '1:command:(%s)' '2:shell:->shell'
    if [[ $state == shell && $words[2] == completions ]]; then
        _values shell bash zsh fish
    fi
}
compdef _zmx_manager zmx-manager
`
	case "fish":
		script = `
complete -c zmx-manager -f
complete -c zmx-manager -n '__fish_is_nth_token 1' -a '%s'
complete -c zmx-manager -n '__fish_is_nth_token 2; and __fish_seen_subcommand_from completions' -a 'bash zsh fish'
`
	default:
		return fmt.Errorf("unsupported shell %q; use bash, zsh or fish", shell)
	}
	state, err := i.readState()
	if err != nil {
		return err
	}
	r, err := i.runtime(state.Current)
	if err != nil {
		return err
	}
	space := r.managed(state.Current)
	if err := privateDir(space.Dir); err != nil {
		return err
	}
	// Native completions obtain session names from the managed zmx list.
	if err := r.command(space, []string{"completions", shell}, false).Run(); err != nil {
		return err
	}
	fmt.Printf(script, managerCommands)
	return nil
}
