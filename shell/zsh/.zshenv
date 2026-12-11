_zmx_manager_source_startup() {
    local overlay=$ZDOTDIR
    if [[ -n $ZMX_MANAGER_ZDOTDIR ]]; then
        ZDOTDIR=$ZMX_MANAGER_ZDOTDIR
    else
        unset ZDOTDIR
    fi
    local startup=${ZDOTDIR:-$HOME}/$1
    [[ ! -r $startup ]] || source "$startup"
    ZMX_MANAGER_ZDOTDIR=${ZDOTDIR-}
    ZDOTDIR=$overlay
}
_zmx_manager_source_startup .zshenv
