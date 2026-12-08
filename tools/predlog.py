"""Prediction log: measure the preview on your own changes.

  predict LIVE UNIT PLAN_JSON LOG   before applying: append the preview (and Terragrunt's own
                                    dependent set) to LOG; write the filters file next to LOG
  judge LIVE LOG [ID]               after applying the filtered set: plan every Terragrunt
                                    dependent that was LEFT OUT; one that changes or fails is a
                                    miss. Appends the verdict to LOG.
  report LOG                        misses and selected/Terragrunt size per judged prediction,
                                    median ratio and total misses

The operator's flow: `terragrunt plan -out=tfplan.bin` in the changed unit, `terraform show
-json tfplan.bin > plan.json`, predict, apply with `terragrunt run --all --filters-file F --
apply`, judge. This script never applies anything; its plans run with -lock=false.
Only on estates whose state you may read (your own or the lab).

usage: GS=tgreach python3 -I tools/predlog.py predict|judge|report ...
"""
import datetime, hashlib, json, os, statistics, subprocess, sys

GS = os.environ.get("GS", "tgreach")
TG = ["terragrunt", "--non-interactive", "--no-color", "--log-level", "error"]


def run(args, cwd):
    return subprocess.run(args, cwd=cwd, capture_output=True, text=True)


def dag(live):
    r = run(TG + ["find", "--json", "--dependencies"], live)
    if r.returncode:
        raise SystemExit("terragrunt find failed: " + r.stderr[-500:])
    deps = {os.path.normpath(f["path"]): [os.path.normpath(d) for d in f.get("dependencies") or []]
            for f in json.loads(r.stdout) if f["type"] == "unit"}
    dependents = {}
    for u, ds in deps.items():
        for d in ds:
            dependents.setdefault(d, []).append(u)
    return deps, dependents


def descendants(unit, dependents):
    seen, todo = set(), [unit]
    while todo:
        for d in dependents.get(todo.pop(), []):
            if d not in seen:
                seen.add(d); todo.append(d)
    return seen


def topo(units, deps):
    order, done = [], set()
    def visit(u):
        if u in done:
            return
        done.add(u)
        for d in deps.get(u, []):
            if d in units:
                visit(d)
        order.append(u)
    for u in sorted(units):
        visit(u)
    return order


def git_head(live):
    r = run(["git", "rev-parse", "HEAD"], live)
    return r.stdout.strip() if r.returncode == 0 else None


def entries(log):
    with open(log) as f:
        return [json.loads(l) for l in f if l.strip()]


def append(log, rec):
    with open(log, "a") as f:
        f.write(json.dumps(rec, sort_keys=True) + "\n")


def predict(live, unit, plan_json, log):
    unit = os.path.normpath(unit)
    r = run([GS, "affected", "--live", live, "--unit", unit, "--plan", plan_json, "--json"], live)
    if r.returncode:
        raise SystemExit("tgreach affected failed: " + r.stderr[-500:])
    a = json.loads(r.stdout)
    _, dependents = dag(live)
    down = descendants(unit, dependents)
    sel = set(a["affected_units"]) | {k["unit"] for k in a["kept_units"]}
    pid = hashlib.sha256(f"{unit}{datetime.datetime.now().isoformat()}".encode()).hexdigest()[:10]
    filters = os.path.join(os.path.dirname(os.path.abspath(log)), f"filters-{pid}.txt")
    f = run([GS, "affected", "--live", live, "--unit", unit, "--plan", plan_json, "--filters"], live)
    if f.returncode:
        raise SystemExit("tgreach affected --filters failed: " + f.stderr[-500:])
    with open(filters, "w") as fh:
        fh.write(f.stdout)
    with open(plan_json, "rb") as fh:
        plan_sha = hashlib.sha256(fh.read()).hexdigest()
    append(log, {"kind": "prediction", "id": pid, "at": datetime.datetime.now().isoformat(timespec="seconds"),
                 "git": git_head(live), "unit": unit, "plan_sha256": plan_sha,
                 "changed_outputs": a["changed_outputs"], "affected": sorted(a["affected_units"]),
                 "kept": a["kept_units"], "unreadable": a["unreadable_units"],
                 "tg_descendants": sorted(down), "selected_downstream": sorted(sel & down),
                 "selected_outside_dag": sorted(sel - down), "filters_file": filters})
    print(f"prediction {pid}: {len(sel & down)} of {len(down)} downstream units selected; filters file {filters}")
    print(f"apply with: terragrunt run --all --filters-file {filters} -- apply   (then: judge {live} {log} {pid})")


def judge(live, log, pid=None):
    preds = [e for e in entries(log) if e["kind"] == "prediction"]
    p = next((e for e in reversed(preds) if pid is None or e["id"] == pid), None)
    if p is None:
        raise SystemExit("no such prediction")
    deps, _ = dag(live)
    selected = set(p["selected_downstream"]) | set(p.get("selected_outside_dag") or []) | {p["unit"]}
    left_out = set(p["tg_descendants"]) - selected
    changed, failed, clean = [], [], []
    for u in topo(left_out, deps):
        r = run(TG + ["run", "--working-dir", u, "--", "plan", "-detailed-exitcode", "-lock=false", "-input=false"], live)
        (clean if r.returncode == 0 else changed if r.returncode == 2 else failed).append(u)
    # JUDGE_ALL=1: also plan every other unit tgreach left out, including units Terragrunt's
    # DAG does not connect to the changed one (a read_terragrunt_config dependency is not in
    # it). A change there is a miss Terragrunt's own selection would make too.
    outside = {"left_out": 0, "changed": [], "failed": []}
    if os.environ.get("JUDGE_ALL") == "1":
        rest = set(deps) - selected - set(p["tg_descendants"])
        outside["left_out"] = len(rest)
        for u in sorted(rest):
            r = run(TG + ["run", "--working-dir", u, "--", "plan", "-detailed-exitcode", "-lock=false", "-input=false"], live)
            if r.returncode == 2:
                outside["changed"].append(u)
            elif r.returncode != 0:
                outside["failed"].append(u)
    # Selected units should be clean now that they were applied; a pending change there means
    # the operator did not apply the whole set, and the verdict is not trustworthy. A selected
    # unit whose plan fails was rightly selected (the change broke it): recorded, not held
    # against the prediction.
    not_applied, selected_failing = [], []
    for u in sorted(selected):
        r = run(TG + ["run", "--working-dir", u, "--", "plan", "-detailed-exitcode", "-lock=false", "-input=false"], live)
        if r.returncode == 2:
            not_applied.append(u)
        elif r.returncode != 0:
            selected_failing.append(u)
    v = {"kind": "verdict", "id": p["id"], "at": datetime.datetime.now().isoformat(timespec="seconds"),
         "git": git_head(live), "left_out": len(left_out), "misses_changed": changed, "misses_failed": failed,
         "selected_not_applied": not_applied, "selected_failing": selected_failing,
         "outside_dag": outside, "trustworthy": not not_applied}
    append(log, v)
    print(json.dumps(v, indent=1))


def report(log):
    es = entries(log)
    preds = {e["id"]: e for e in es if e["kind"] == "prediction"}
    verdicts = {e["id"]: e for e in es if e["kind"] == "verdict"}
    ratios, misses, untrusted = [], 0, 0
    for pid, p in preds.items():
        v = verdicts.get(pid)
        n_tg = len(p["tg_descendants"])
        ratio = len(p["selected_downstream"]) / n_tg if n_tg else None
        status = "unjudged"
        if v:
            od = v.get("outside_dag") or {}
            m = len(v["misses_changed"]) + len(v["misses_failed"]) + len(od.get("changed", [])) + len(od.get("failed", []))
            status = f"misses {m}" + ("" if v["trustworthy"] else " (selected set not fully applied: not counted)")
            if v["trustworthy"]:
                misses += m
                if ratio is not None:
                    ratios.append(ratio)
            else:
                untrusted += 1
        print(f"{pid} {p['unit']}: {len(p['selected_downstream'])}/{n_tg} downstream selected; {status}")
    print(json.dumps({"predictions": len(preds), "judged_trustworthy": len(ratios), "untrusted": untrusted,
                      "misses": misses, "median_selected_over_tg": statistics.median(ratios) if ratios else None}))


if __name__ == "__main__":
    cmd, args = sys.argv[1], sys.argv[2:]
    {"predict": predict, "judge": judge, "report": report}[cmd](*args)
