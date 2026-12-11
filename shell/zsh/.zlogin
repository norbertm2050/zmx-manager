_zmx_manager_source_startup .zlogin
if [[ -n $ZMX_MANAGER_ZDOTDIR ]]; then
    ZDOTDIR=$ZMX_MANAGER_ZDOTDIR
else
    unset ZDOTDIR
fi
unset ZMX_MANAGER_ZDOTDIR
unfunction _zmx_manager_source_startup

_zmx_manager_update_zsh_prompt() {
    local result=$? marker=${_zmx_manager_zsh_marker-}
    if [[ -n $marker ]]; then
        PROMPT=${PROMPT/"$marker"/}
    fi
    _zmx_manager_zsh_marker="[${ZMX_SESSION//[![:alnum:]_.:@ -]/?}] "
    if [[ -n ${ZMX_SESSION-} ]]; then
        PROMPT=$_zmx_manager_zsh_marker$PROMPT
    else
        _zmx_manager_zsh_marker=
    fi
    return $result
}
autoload -Uz add-zsh-hook
add-zsh-hook precmd _zmx_manager_update_zsh_prompt
