# Debian 11 (bullseye) left LTS on 2026-08-31. deb.debian.org still serves
# package lists that name security updates its pool no longer has (404 on
# install), so this base points apt at archive.debian.org, where bullseye
# and bullseye-security now live (still signed: apt checks the Release
# files with the keys in the image). bench/run.sh builds it as
# onduty-bench/base:debian-11 and uses it as BASE when DISTRO=debian:11.
FROM debian:11
RUN rm -f /etc/apt/sources.list.d/* \
    && printf '%s\n' \
      'deb http://archive.debian.org/debian bullseye main' \
      'deb http://archive.debian.org/debian bullseye-updates main' \
      'deb http://archive.debian.org/debian-security bullseye-security main' \
      >/etc/apt/sources.list
