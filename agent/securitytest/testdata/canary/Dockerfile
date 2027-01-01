# syntax=docker/dockerfile:1
# Test host with secrets where an inventory would look; CANARY is unique per run.
FROM debian:13-slim
ARG CANARY
RUN set -eu; \
    useradd -u 1000 -m app; \
    echo "API_KEY=$CANARY" > /etc/app.env; \
    mkdir -p /root/.aws /root/.docker /home/app/.ssh /home/app/web/node_modules/leftpad-canary \
      /home/app/py/lib/python3.13/site-packages/canarypkg-1.0.dist-info; \
    printf '[default]\naws_access_key_id = AKIA%s\naws_secret_access_key = %s\n' "$CANARY" "$CANARY" > /root/.aws/credentials; \
    printf '{"auths":{"registry.example":{"auth":"%s"}}}\n' "$CANARY" > /root/.docker/config.json; \
    printf -- '-----BEGIN OPENSSH PRIVATE KEY-----\n%s\n-----END OPENSSH PRIVATE KEY-----\n' "$CANARY" > /home/app/.ssh/id_ed25519; \
    printf '//registry.npmjs.org/:_authToken=%s\n' "$CANARY" > /home/app/.npmrc; \
    printf 'DATABASE_URL=postgres://app:%s@db/app\n' "$CANARY" > /home/app/web/.env; \
    printf '{"name":"web","version":"1.0.0","dependencies":{"leftpad-canary":"1.0.0"},"config":{"token":"%s"}}\n' "$CANARY" > /home/app/web/package.json; \
    printf '{"name":"leftpad-canary","version":"1.0.0","description":"%s","author":"%s","repository":"https://%s@github.com/x/y"}\n' \
      "$CANARY" "$CANARY" "$CANARY" > /home/app/web/node_modules/leftpad-canary/package.json; \
    printf 'Metadata-Version: 2.1\nName: canarypkg\nVersion: 1.0\nSummary: %s\nAuthor-email: %s@example.com\nHome-page: https://%s@example.com\n' \
      "$CANARY" "$CANARY" "$CANARY" > /home/app/py/lib/python3.13/site-packages/canarypkg-1.0.dist-info/METADATA; \
    chown -R 1000:1000 /home/app; chmod -R go-rwx /home/app /root
# Certificates: the key block of a combined PEM carries the canary, and a .key file and a
# Let's Encrypt privkey.pem hold certificates named after it, so opening them would leak it.
RUN set -eu; \
    apt-get update -qq && apt-get install -y -qq --no-install-recommends openssl >/dev/null && rm -rf /var/lib/apt/lists/*; \
    mk() { openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=$1" -days 30 -keyout "$2" -out "$3" 2>/dev/null; }; \
    mkdir -p /etc/haproxy/certs /etc/nginx/ssl /etc/letsencrypt/live/canary; \
    mk shop.example.com /tmp/k.pem /etc/haproxy/certs/shop.pem; \
    { printf -- '-----BEGIN PRIVATE KEY-----\nComment: %s\n\n' "$CANARY"; sed 1d /tmp/k.pem; } >> /etc/haproxy/certs/shop.pem; \
    mk "$CANARY.example.com" /tmp/k.pem /etc/nginx/ssl/server.key; \
    mk "$CANARY.example.org" /tmp/k.pem /etc/letsencrypt/live/canary/privkey.pem; \
    rm /tmp/k.pem; chmod -R go-rwx /etc/haproxy/certs /etc/nginx/ssl /etc/letsencrypt
