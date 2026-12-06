# Fresh Ubuntu boxes for test/run.sh.
#
#   --target full (default): a non-root user with passwordless sudo, zsh, git,
#     curl and ca-certificates. Nothing else; dots downloads chezmoi and mise.
#   --target corp: a non-root user with only git and zsh, for
#     `dots init --profile corp`, which must install nothing.
FROM ubuntu:24.04 AS corp

ARG USERNAME=tester
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends git zsh \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --shell /bin/zsh "$USERNAME"

USER $USERNAME
WORKDIR /home/$USERNAME
CMD ["sleep", "infinity"]

FROM corp AS full

ARG USERNAME=tester
USER root
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends sudo curl ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && printf '%s ALL=(ALL) NOPASSWD: ALL\n' "$USERNAME" > "/etc/sudoers.d/$USERNAME" \
 && chmod 0440 "/etc/sudoers.d/$USERNAME"

USER $USERNAME
