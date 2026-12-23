# https://just.systems

default:
    echo 'Hello, world!'

# ── git ──────────────────────────────────────────────

# fetch all remotes
fetch:
    git fetch --all --prune

# pull from origin
pull:
    git pull origin $(git branch --show-current)

# push to origin
push-origin:
    git push origin $(git branch --show-current)

# push to gitcode
push-gitcode:
    git push gitcode $(git branch --show-current)

# push to gitee
push-gitee:
    git push gitee $(git branch --show-current)

# push to all remotes (origin, gitcode, gitee)
push-all:
    just push-origin
    just push-gitcode
    just push-gitee

alias p := push-origin
alias f := fetch
