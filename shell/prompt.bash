# Source from an interactive Bash shell after initializing the prompt.
[[ $- == *i* && -n ${ZMX_SESSION-} ]] || return 0

__zmx_manager_update_prompt() {
    local status=$? marker='${__zmx_manager_prompt_label}' prompt=${PS1-}

    # Conda can move its environment label ahead of the session marker.
    prompt=${prompt/"$marker"/}
    if [[ -n ${ZMX_SESSION-} ]] && shopt -q promptvars; then
        __zmx_manager_prompt_label="[${ZMX_SESSION//[[:cntrl:]]/?}] "
        PS1=$marker$prompt
    else
        PS1=$prompt
    fi
    return "$status"
}

if [[ ${__zmx_manager_prompt_registered-} != yes ]]; then
    if [[ $(declare -p PROMPT_COMMAND 2>/dev/null) == 'declare -a '* ]]; then
        PROMPT_COMMAND+=(__zmx_manager_update_prompt)
    else
        PROMPT_COMMAND=${PROMPT_COMMAND:+$PROMPT_COMMAND$'\n'}__zmx_manager_update_prompt
    fi
    __zmx_manager_prompt_registered=yes
fi
