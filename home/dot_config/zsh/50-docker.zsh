# docker and docker-compose shortcuts.
(( $+commands[docker] )) || return 0

# dssh <container>: a bash shell in a running container
dssh() {
    [ -n "$1" ] && docker exec -it $@ /bin/bash
}

# dexec <container> <cmd>: run a command in a running container
dexec() {
    [ -n "$1" ] && docker exec -it $@
}

dls() {
    docker container ls $@
}

dstart() {
    docker container start $@
}

dstop() {
    docker container stop $@
}

# dlog <container>: follow a container's logs
dlog() {
    docker container logs -f $@
}

# drm <container>: stop and remove containers
drm() {
    docker container stop $@ && docker rm -f $@
}

# compose: up in the background, stop, follow logs, stop and remove
dcup() {
    docker-compose up -d $@
}

dcstop() {
    docker-compose stop $@
}

dclog() {
    docker-compose logs -f $@
}

dcrm() {
    docker-compose stop && docker-compose rm -f $@
}
