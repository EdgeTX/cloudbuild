FROM golang:1.27-trixie AS builder

RUN mkdir /build
ADD . /build/
WORKDIR /build

RUN make build

FROM node:24-slim AS ui-builder

RUN mkdir /build
WORKDIR /build

ADD ui/package*.json /build/ui/
RUN npm ci --prefix ui/

ADD . /build/
RUN npm run build --prefix ui/

FROM debian:trixie-slim
RUN apt-get update \
    && apt-get -y install curl gnupg2 git podman dumb-init \
    && rm -rf /var/lib/apt/lists/*

RUN useradd --create-home --shell /bin/bash rootless
RUN mkdir -p /home/rootless/src
WORKDIR /home/rootless/src

# New volumes get the owner of these folders.
RUN install -d -o rootless -g rootless /home/rootless/data static/firmwares

USER rootless
COPY --from=builder /build/bin/ebuild ./
COPY --from=builder /build/targets.json ./
COPY --from=ui-builder /build/static ./static

ENTRYPOINT ["/usr/bin/dumb-init", "--"]
CMD ["bash"]
