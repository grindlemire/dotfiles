# A fresh Arch box for test/run.sh: a non-root user with passwordless sudo and
# the few things `dots init` expects to find. Nothing else is preinstalled; dots
# downloads chezmoi and mise itself.
#
# The official archlinux image is amd64 only; run.sh builds it with
# --platform linux/amd64 (emulated on arm64 hosts).
FROM archlinux:latest

# pacman's download sandbox fails under amd64 emulation ("error restricting
# syscalls via seccomp"), and its 10-second low-speed timeout trips on slow
# links; this is a throwaway test image, so turn both off.
RUN sed -i '/^\[options\]/a DisableSandbox\nDisableDownloadTimeout' /etc/pacman.conf \
 && pacman -Syu --noconfirm --needed sudo zsh git curl ca-certificates \
 && pacman -Scc --noconfirm

ARG USERNAME=tester
RUN useradd --create-home --shell /bin/zsh "$USERNAME" \
 && printf '%s ALL=(ALL) NOPASSWD: ALL\n' "$USERNAME" > "/etc/sudoers.d/$USERNAME" \
 && chmod 0440 "/etc/sudoers.d/$USERNAME"

USER $USERNAME
WORKDIR /home/$USERNAME
CMD ["sleep", "infinity"]
