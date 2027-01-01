"""Compares an agent dry-run report with the ground truth of a test host.

Usage: python3 -I compare.py report.json os.txt
"""
import json
import sys

report = json.load(open(sys.argv[1]))
truth = {}
for line in open(sys.argv[2]):
    name, _, version = line.strip().partition(" ")
    truth[name] = version
pkgs = report.get("packages", [])
os_pkgs = {p["name"]: p["version"] for p in pkgs if p["kind"] == "os_package"}
missing = sorted(set(truth) - set(os_pkgs))
extra = sorted(set(os_pkgs) - set(truth))
wrong = sorted(n for n in set(truth) & set(os_pkgs) if truth[n] != os_pkgs[n])
print(f"os: {report['host'].get('os_name')} {report['host'].get('os_version')}, restricted={report['restricted']}")
print(f"os packages: {len(truth)} installed, {len(os_pkgs)} reported, missing {missing[:10]}, extra {extra[:10]}, wrong version {wrong[:10]}")
apps = {
    ("pypi", "flask", "3.1.0"), ("npm", "express", "4.21.2"), ("composer", "monolog/monolog", "3.8.1"),
    ("maven", "commons-lang3", "3.17.0"), ("go", "go", "1.27.4"),
}
private = {(p["ecosystem"], p["name"], p["version"]) for p in pkgs if p.get("location", "").startswith("/home/app/")}
for a in sorted(apps):
    print(f"app {a[0]:9} {a[1]:16} {a[2]:7} {'found' if a in private else 'MISSING'}")
runtimes = sorted({(p["name"], p["version"]) for p in pkgs if p["kind"] == "runtime"})
print("runtimes:", runtimes)
missing_rt = {"php", "python", "nodejs", "go"} - {r[0] for r in runtimes}
print("libraries in /home/app:", sum(1 for p in pkgs if p["kind"] == "library" and p.get("location", "").startswith("/home/app/")))
certs = {c["path"]: c for c in report.get("certificates", [])}
want_certs = {"/etc/nginx/ssl/www.crt"}
if not report["restricted"]:
    want_certs |= {"/etc/letsencrypt/live/shop.example.com/cert.pem", "/etc/haproxy/certs/mail.pem"}
print("certificates:", sorted(certs), "want", sorted(want_certs))
ok = not missing and not wrong and not missing_rt and all(a in private for a in apps) and set(certs) == want_certs
if missing_rt:
    print("missing runtimes:", sorted(missing_rt))
print("RESULT:", "OK" if ok else "DIFFERENT")
