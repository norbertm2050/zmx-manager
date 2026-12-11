if set -q ZMX_SESSION; and test -n "$ZMX_SESSION"
    if not functions -q __zmx_manager_original_prompt
        functions -c fish_prompt __zmx_manager_original_prompt
        function fish_prompt
            set -l prompt_status $status
            printf '[%s] ' "$ZMX_SESSION"
            # Restore the previous command's status for themes that display it.
            __zmx_manager_status $prompt_status
            __zmx_manager_original_prompt
        end
        function __zmx_manager_status
            return $argv[1]
        end
    end
end
