#!/usr/bin/env python3
"""Gate the analyzed GitHub ref on open security alerts; keep review in GitHub."""

import json
import os
import re
import urllib.parse
import urllib.request


repository = os.environ["GITHUB_REPOSITORY"]
ref = os.environ["GITHUB_REF"]
language = os.environ["CODEQL_LANGUAGE"]
token = os.environ["GH_TOKEN"]
prefix = "go/" if language == "go" else "js/"

query = urllib.parse.urlencode({"state": "open", "ref": ref, "per_page": "100"})
next_url = f"https://api.github.com/repos/{repository}/code-scanning/alerts?{query}"

alerts = []
while next_url:
    if not next_url.startswith("https://api.github.com/"):
        raise ValueError("Unexpected pagination URL outside GitHub API")
    req = urllib.request.Request(
        next_url,
        headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/vnd.github+json",
            "X-GitHub-Api-Version": "2022-11-28",
            "User-Agent": "dupabase-codeql-gate",
        },
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        page = json.load(resp)
        link = resp.headers.get("Link", "")
    for alert in page:
        if (
            alert.get("tool", {}).get("name") == "CodeQL"
            and alert.get("rule", {}).get("id", "").startswith(prefix)
            and alert.get("rule", {}).get("security_severity_level")
        ):
            alerts.append(alert)
    match = re.search(r'<([^>]+)>;\s*rel="next"', link)
    next_url = match.group(1) if match else None

for alert in alerts:
    location = alert["most_recent_instance"]["location"]
    print(
        f"Open security alert #{alert['number']}: {alert['rule']['id']} "
        f"at {location['path']}:{location['start_line']}"
    )
print(f"CodeQL {language}: {len(alerts)} open security alerts on {ref}")
raise SystemExit(bool(alerts))
