# Python virtualenv helpers. venv/venv3 create ./venv if needed and enter
# it, pointing PYTHONPATH at the current folder; run again (or vend) to leave.

venv() {
    if [ "$PYTHONPATH" = "$(pwd)" ]; then
        vend
        return
    fi
    if [ ! -d venv ]; then
        if (( ! $+commands[virtualenv] )); then
            echo "venv: virtualenv isn't installed; try venv3" >&2
            return 1
        fi
        virtualenv venv
    fi
    export _OLD_VIRTUAL_PYTHONPATH=${PYTHONPATH}
    export PYTHONPATH=$(pwd)
    source venv/bin/activate
}

venv3() {
    if [ "$PYTHONPATH" = "$(pwd)" ]; then
        vend
        return
    fi
    [ -d venv ] || python3 -m venv venv || return 1
    export _OLD_VIRTUAL_PYTHONPATH=${PYTHONPATH}
    export PYTHONPATH=$(pwd)
    source venv/bin/activate
}

vend() {
    export PYTHONPATH=${_OLD_VIRTUAL_PYTHONPATH}
    unset _OLD_VIRTUAL_PYTHONPATH
    deactivate
}
