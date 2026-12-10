ARG BASE=debian:12
FROM ${BASE}
# A vendor agent whose post-install script waits forever for its license
# server: installing it leaves the package manager hung, holding its lock.
RUN mkdir -p /opt/build && printf '%s\n' '#!/bin/sh' \
      '# vendor-agent registration: waits until the license server answers' \
      'while :; do sleep 30; done' > /opt/build/register && chmod 755 /opt/build/register
RUN if command -v apt-get >/dev/null; then \
      mkdir -p /opt/build/deb/DEBIAN /opt/build/deb/opt/vendor-agent \
      && cp /opt/build/register /opt/build/deb/opt/vendor-agent/register \
      && printf 'Package: vendor-agent\nVersion: 2.4.1\nArchitecture: all\nMaintainer: Vendor <support@vendor.example>\nDescription: vendor monitoring agent\n' > /opt/build/deb/DEBIAN/control \
      && printf '#!/bin/sh\n/opt/vendor-agent/register --wait\n' > /opt/build/deb/DEBIAN/postinst \
      && chmod 755 /opt/build/deb/DEBIAN/postinst \
      && dpkg-deb --build /opt/build/deb /opt/vendor-agent_2.4.1_all.deb; \
    else dnf install -y rpm-build && dnf clean all \
      && printf '%s\n' 'Name: vendor-agent' 'Version: 2.4.1' 'Release: 1' 'Summary: vendor monitoring agent' \
         'License: Proprietary' 'BuildArch: noarch' '%description' 'vendor monitoring agent' \
         '%install' 'mkdir -p %{buildroot}/opt/vendor-agent' \
         'install -m755 /opt/build/register %{buildroot}/opt/vendor-agent/register' \
         '%files' '/opt/vendor-agent/register' '%post' '/opt/vendor-agent/register --wait' > /opt/build/vendor-agent.spec \
      && rpmbuild -bb /opt/build/vendor-agent.spec >/dev/null \
      && cp ~/rpmbuild/RPMS/noarch/vendor-agent-2.4.1-1.noarch.rpm /opt/; \
    fi
COPY setup.sh /setup.sh
RUN chmod +x /setup.sh
CMD ["/setup.sh"]
