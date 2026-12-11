# A development copy of the platform box (CT 117): the same Alpine with
# OpenRC as PID 1, so the real Ansible role installs into it the way it does
# on Proxmox. Privileged, for Docker inside it. Never for anything live.
FROM alpine:latest
RUN apk add --no-cache openrc python3 bash \
 && sed -i 's/^#\?rc_sys=.*/rc_sys="lxc"/' /etc/rc.conf \
 && sed -i '/getty/d' /etc/inittab \
 # Proxmox writes this file into a CT; Docker sets eth0 up itself.
 && printf 'auto lo\niface lo inet loopback\n\nauto eth0\niface eth0 inet manual\n' > /etc/network/interfaces
# Root on purpose: OpenRC boots as PID 1 here, as in a real CT. Dev only.
# nosemgrep: dockerfile.security.missing-user.missing-user
CMD ["/sbin/init"]
