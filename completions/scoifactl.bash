# Source this file in Bash to enable local completion for scoifactl.
_scoifactl_complete() {
    local current=${COMP_WORDS[COMP_CWORD]}
    local previous=${COMP_WORDS[COMP_CWORD-1]}
    local candidates='-h --help'
    COMPREPLY=()

    if (( COMP_CWORD == 1 )); then
        candidates+=' help doctor node cluster services version'
    elif (( COMP_CWORD == 2 )) && [[ ${COMP_WORDS[1]} == @(node|cluster|services) ]]; then
        case ${COMP_WORDS[1]} in
            node) candidates+=' inspect prepare validate' ;;
            cluster) candidates+=' status' ;;
            services) candidates+=' list inspect' ;;
        esac
    else
        case ${COMP_WORDS[1]} in
            doctor) candidates+=' --arch' ;;
            version) ;;
            node|cluster|services)
                case "${COMP_WORDS[1]} ${COMP_WORDS[2]}" in
                    'node inspect') candidates+=' --root' ;;
                    'node prepare')
                        candidates+=' --arch --hostname --operator --public-key --interface --state-version --network-manager --output'
                        ;;
                    'node validate') candidates+=' --arch --config --flake' ;;
                    'cluster status') candidates+=' --kubeconfig --context' ;;
                    'services list'|'services inspect') candidates+=' --kubeconfig --context --namespace' ;;
                    *) return 0 ;;
                esac
                ;;
            *) return 0 ;;
        esac

        case $previous in
            --arch) candidates='amd64 arm64' ;;
            --root|--flake)
                compopt -o dirnames
                return 0
                ;;
            --config|--public-key|--output|--kubeconfig)
                compopt -o default
                return 0
                ;;
            --hostname|--operator|--interface|--state-version|--context|--namespace|--)
                return 0
                ;;
        esac
    fi

    mapfile -t COMPREPLY < <(compgen -W "$candidates" -- "$current")
}

complete -F _scoifactl_complete scoifactl
