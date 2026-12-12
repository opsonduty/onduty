# CentOS 7 reached EOL on 2024-06-30: mirror.centos.org and the EPEL 7
# mirrors are gone. This base points yum at vault.centos.org (7.9.2009, the
# last release), with the kernel.org copy of the vault as a fallback
# (vault.centos.org answers some requests with 403 under load), and at the
# EPEL 7 archive (nginx comes from EPEL on CentOS 7), still signature-checked
# with the key from epel-release. bench/run.sh builds it as
# onduty-bench/base:centos-7 and uses it as BASE when DISTRO=centos:7.
FROM centos:7
RUN rm -f /etc/yum.repos.d/*.repo \
    && for r in os updates extras; do \
         printf '[%s]\nname=CentOS 7.9.2009 %s (vault)\nbaseurl=https://vault.centos.org/7.9.2009/%s/$basearch/\n        https://archive.kernel.org/centos-vault/7.9.2009/%s/$basearch/\nfailovermethod=priority\ngpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-CentOS-7\n\n' \
           "$r" "$r" "$r" "$r" >>/etc/yum.repos.d/vault.repo; \
       done \
    && yum install -y epel-release && rm -f /etc/yum.repos.d/epel*.repo \
    && printf '[epel]\nname=EPEL 7 (archive)\nbaseurl=https://archives.fedoraproject.org/pub/archive/epel/7/$basearch/\ngpgcheck=1\ngpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-EPEL-7\n' \
         >/etc/yum.repos.d/epel.repo \
    && echo 'retries=10' >>/etc/yum.conf \
    && yum makecache -y && yum clean all
