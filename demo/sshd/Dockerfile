FROM ubuntu:24.04
RUN apt-get update \
 && apt-get install -y --no-install-recommends openssh-server \
 && rm -rf /var/lib/apt/lists/* /etc/ssh/ssh_host_* \
 && useradd -m -s /bin/bash -p '*' deploy \
 && mkdir -p /run/sshd /etc/ssh/auth_principals
COPY sshd_config /etc/ssh/sshd_config
COPY start.sh /start.sh
CMD ["/bin/sh", "/start.sh"]
