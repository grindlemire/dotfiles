# git helpers. GitStack's gs owns the name gs, so no alias may shadow it.
(( $+commands[git] )) || return 0

unalias gs 2>/dev/null
unfunction gs 2>/dev/null

has_param() {
    local term="$1"
    shift
    for arg; do
        if [[ $arg == "$term" ]]; then
            return 0
        fi
    done
    return 1
}

# gprune [--dry]: delete local branches already merged into the default
# branch: regular merges, squash merges, and branches whose remote is gone.
gprune() {
    local default_branch=$(git symbolic-ref refs/remotes/origin/HEAD 2>/dev/null | sed 's@^refs/remotes/origin/@@')
    if [[ -z "$default_branch" ]]; then
        default_branch=$(git branch -l main master | sed 's/^[* ]*//' | head -1)
    fi
    if [[ -z "$default_branch" ]]; then
        echo "Could not determine default branch"; return 1
    fi

    local dry=false
    if has_param '--dry' "$@"; then
        dry=true
    else
        git fetch --prune --all
    fi

    git checkout -q "$default_branch"

    local merged_branches=$(git branch --merged "$default_branch" | sed 's/^[* ]*//' | grep -v "^${default_branch}$")

    git for-each-ref refs/heads/ "--format=%(refname:short)" | while read branch; do
        [[ "$branch" == "$default_branch" ]] && continue
        local dominated=false

        # check 1: regular merge
        if echo "$merged_branches" | grep -qx "$branch"; then
            dominated=true
        fi

        # check 2: squash merge (commit-tree trick)
        if ! $dominated; then
            local mergeBase=$(git merge-base "$default_branch" "$branch" 2>/dev/null)
            if [[ -n "$mergeBase" ]] && \
               [[ $(git cherry "$default_branch" $(git commit-tree $(git rev-parse "$branch^{tree}") -p $mergeBase -m _) 2>/dev/null) == "-"* ]]; then
                dominated=true
            fi
        fi

        # check 3: the branch's remote was deleted (merged and cleaned up)
        if ! $dominated; then
            local remote_ref=$(git config "branch.${branch}.merge" 2>/dev/null)
            local remote=$(git config "branch.${branch}.remote" 2>/dev/null)
            if [[ -n "$remote_ref" && -n "$remote" ]] && ! git rev-parse --verify "${remote}/${branch}" &>/dev/null; then
                dominated=true
            fi
        fi

        if $dominated; then
            if $dry; then
                echo "${Green}$branch ${Color_Off}is merged into $default_branch and can be deleted"
            else
                git branch -D "$branch"
            fi
        fi
    done
    return 0
}

# clone <owner/repo>: clone from GitHub over SSH
clone() {
    git clone git@github.com:$1
}

# gpull/gpush [branch]: pull or push the current (or named) branch
gpull() {
    local BRANCH=$(rawbranch)
    [ -n "$1" ] && BRANCH=$1
    local CMD="git pull origin ${BRANCH}"
    echo -e "${Green} Running Cmd:\n    ${CMD} ${Color_Off}\n"
    eval "$CMD"
}

gpush() {
    local BRANCH=$(rawbranch)
    [ -n "$1" ] && BRANCH=$1
    if [ -n "$(git status --porcelain)" ]; then
        echo -e "${Red}Uncommitted changes stay local; only commits are pushed.${Color_Off}"
    fi
    local CMD="git push origin ${BRANCH}"
    echo -e "${Green} Running Cmd:\n    ${CMD} ${Color_Off}\n"
    eval "$CMD"
}

gadd() {
    local CMD="git add ."
    echo -e "${Green} Running Cmd:\n    ${CMD} ${Color_Off}\n"
    eval "$CMD"
}

grevert() {
    git reset --hard HEAD~1
}

grollback() {
    git revert --no-edit HEAD
}

gstat() {
    git status -sb
}

# glog [range]: pretty log, the last 10 commits by default
glog() {
    git log --graph --pretty=format:'%C(yellow)%h%Creset -%C(auto)%d%Creset %s %C(green)(%cr) %C(bold blue)<%an>%Creset' --abbrev-commit "${@:-HEAD~10..HEAD}"
}

# gdiff/gdiffs: diff and staged diff through a pager
gdiff() {
    git diff --color=always "$@" | less -R
}

gdiffs() {
    git diff --staged --color=always "$@" | less -R
}

# grelease [-push] [patch|minor|major]: tag and push the next vX.Y.Z; with
# -push, also create a GitHub release with notes written by Claude.
grelease() {
    local create_release=false
    if [ "$1" = "-push" ]; then
        create_release=true
        shift
    fi
    local version_type="${1:-patch}"

    if [[ ! "$version_type" =~ ^(patch|minor|major)$ ]]; then
        echo -e "${Red}Error: Version type must be patch, minor, or major${Color_Off}"
        return 1
    fi

    echo -e "${Green}Fetching latest tags...${Color_Off}"
    git fetch --tags --quiet

    local latest_tag=$(git tag -l 'v*' | sort -V | tail -n 1)
    if [ -z "$latest_tag" ]; then
        latest_tag="v0.0.0"
        echo -e "${Green}No existing tags found, starting from v0.0.0${Color_Off}"
    else
        echo -e "${Green}Current latest tag: ${latest_tag}${Color_Off}"
    fi

    local version="${latest_tag#v}"
    local major minor patch
    IFS='.' read -r major minor patch <<< "$version"
    major=${major:-0}
    minor=${minor:-0}
    patch=${patch:-0}

    case "$version_type" in
        major) major=$((major + 1)); minor=0; patch=0 ;;
        minor) minor=$((minor + 1)); patch=0 ;;
        patch) patch=$((patch + 1)) ;;
    esac

    local new_version="v${major}.${minor}.${patch}"
    echo -e "${Green}New version: ${new_version}${Color_Off}"

    if git rev-parse "$new_version" >/dev/null 2>&1; then
        echo -e "${Red}Error: Tag ${new_version} already exists${Color_Off}"
        return 1
    fi

    local CMD="git tag -a ${new_version} -m \"Release ${new_version}\""
    echo -e "${Green}Running Cmd:\n    ${CMD}${Color_Off}\n"
    if ! eval "$CMD"; then
        echo -e "${Red}Error: Failed to create tag${Color_Off}"
        return 1
    fi

    CMD="git push origin ${new_version}"
    echo -e "\n${Green}Running Cmd:\n    ${CMD}${Color_Off}\n"
    if ! eval "$CMD"; then
        echo -e "${Red}Error: Failed to push tag${Color_Off}"
        return 1
    fi

    if [ "$create_release" = true ]; then
        if (( ! $+commands[gh] )); then
            echo -e "${Red}Error: gh isn't installed; tag pushed, no release created${Color_Off}"
            return 1
        fi
        echo -e "${Green}Generating release notes...${Color_Off}"
        local commit_log
        if [ "$latest_tag" = "v0.0.0" ]; then
            commit_log=$(git log --oneline HEAD)
        else
            commit_log=$(git log --oneline ${latest_tag}..${new_version})
        fi

        local release_body=""
        if (( $+commands[claude] )); then
            release_body=$(echo "$commit_log" | claude -p "Generate release notes in markdown for these commits. Include a brief summary and bullet points for notable changes. Output ONLY the markdown." 2>/dev/null)
        fi
        if [ -z "$release_body" ]; then
            release_body="$commit_log"
            echo -e "${Red}No release notes from Claude, using the commit log${Color_Off}"
        fi

        local notes_file=$(mktemp)
        echo "$release_body" > "$notes_file"
        CMD="gh release create ${new_version} --title \"${new_version}\" --notes-file \"${notes_file}\""
        echo -e "${Green}Running Cmd:\n    ${CMD}${Color_Off}\n"
        eval "$CMD"
        local release_exit=$?
        rm -f "$notes_file"
        if [ $release_exit -ne 0 ]; then
            echo -e "${Red}Error: Failed to create GitHub release${Color_Off}"
            return 1
        fi
    fi
    return 0
}
