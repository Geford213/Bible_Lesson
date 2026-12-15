#!/usr/bin/env python3
"""Gate only fixable HIGH/CRITICAL vulnerabilities; preserve all findings in JSON."""
from __future__ import annotations

import json
import sys
from pathlib import Path


def main() -> None:
    if len(sys.argv) != 2:
        raise SystemExit("Usage: check_trivy_report.py REPORT.json")
    report = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
    counts = {"CRITICAL": 0, "HIGH": 0}
    fixable = []
    unfixed = []
    for result in report.get("Results") or []:
        for item in result.get("Vulnerabilities") or []:
            severity = str(item.get("Severity", "UNKNOWN")).upper()
            if severity not in counts:
                continue
            counts[severity] += 1
            fixed = str(item.get("FixedVersion") or "").strip()
            finding = {
                "id": item.get("VulnerabilityID", "unknown"),
                "package": item.get("PkgName", "unknown"),
                "installed": item.get("InstalledVersion", "unknown"),
                "fixed": fixed,
                "severity": severity,
            }
            if fixed and fixed.lower() not in {"none", "n/a", "unknown"}:
                fixable.append(finding)
            else:
                unfixed.append(finding)
    print(
        f"Trivy findings: HIGH={counts['HIGH']}, CRITICAL={counts['CRITICAL']}, "
        f"fixable_HC={len(fixable)}, unfixable_HC={len(unfixed)}"
    )
    if unfixed:
        print("Unfixed HIGH/CRITICAL findings are retained in the uploaded JSON report:")
        for item in unfixed:
            print(f"  {item['severity']} {item['id']} {item['package']} {item['installed']}")
    if fixable:
        print("Fixable HIGH/CRITICAL findings must be remediated:")
        for item in fixable:
            print(f"  {item['severity']} {item['id']} {item['package']} {item['installed']} -> {item['fixed']}")
        raise SystemExit(1)


if __name__ == "__main__":
    main()
