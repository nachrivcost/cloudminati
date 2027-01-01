# syntax=docker/dockerfile:1
# Test hosts for the agent's host inventory and certificates: docker build --build-arg BASE=debian|rhel|alpine.
ARG BASE=debian
FROM golang:1.27.4-trixie AS go
COPY hello.go /src/
RUN cd /src && CGO_ENABLED=0 go build -o /hello hello.go

FROM debian:13-slim AS debian
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
      php-cli python3 python3-venv nodejs npm openssl ca-certificates >/dev/null && rm -rf /var/lib/apt/lists/*
RUN useradd -u 1000 -m app
RUN mkdir /truth && dpkg-query -W -f '${Package} ${Version}\n' | sort > /truth/os.txt

FROM registry.access.redhat.com/ubi9/ubi:latest AS rhel
RUN dnf install -y -q php-cli python3 python3-pip nodejs npm shadow-utils openssl ca-certificates >/dev/null && dnf clean all
RUN useradd -u 1000 -m app
RUN mkdir /truth && rpm -qa --qf '%{NAME} %|EPOCH?{%{EPOCH}:}:{}|%{VERSION}-%{RELEASE}\n' | grep -v '^gpg-pubkey ' | sort > /truth/os.txt

FROM alpine:3.22 AS alpine
RUN apk add -q --no-cache php83 python3 nodejs npm openssl ca-certificates
RUN adduser -D -u 1000 app
RUN mkdir /truth && apk info -v 2>/dev/null | sed -E 's/^(.+)-([^-]+-r[0-9]+)$/\1 \2/' | sort > /truth/os.txt

FROM ${BASE}
COPY installed.json /tmp/apps/
COPY --from=go /hello /tmp/apps/hello
ADD https://repo1.maven.org/maven2/org/apache/commons/commons-lang3/3.17.0/commons-lang3-3.17.0.jar /tmp/apps/
COPY apps.sh certs.sh /tmp/apps/
RUN sh /tmp/apps/apps.sh && sh /tmp/apps/certs.sh && rm -rf /tmp/apps /root/.npm /root/.cache
