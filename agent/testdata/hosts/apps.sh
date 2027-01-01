#!/bin/sh
# Installs the test apps of the five ecosystems under /home/app, readable only by its owner.
set -eu
mkdir -p /home/app/py /home/app/web /home/app/php/vendor/composer /home/app/java/lib /home/app/bin
python3 -m venv /home/app/py/venv
/home/app/py/venv/bin/pip install -q --disable-pip-version-check flask==3.1.0
cd /home/app/web && npm install --silent --no-audit --no-fund express@4.21.2 >/dev/null
cp /tmp/apps/installed.json /home/app/php/vendor/composer/installed.json
cp /tmp/apps/commons-lang3-3.17.0.jar /home/app/java/lib/
cp /tmp/apps/hello /home/app/bin/hello
chown -R 1000:1000 /home/app
chmod -R go-rwx /home/app
