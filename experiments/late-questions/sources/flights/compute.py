"""Regenerate four historical operations cases from the CC0 nycflights13 release."""
from __future__ import annotations

import hashlib
import json
import sys
from dataclasses import dataclass
from pathlib import Path
from urllib.request import urlopen

BASE = Path(__file__).resolve().parent
sys.path.insert(0, str(BASE / "deps"))
import pandas as pd
import pyreadr

URL = "https://raw.githubusercontent.com/tidyverse/nycflights13/main/data/flights.rda"
SHA = "30252b3d787e832c1f7c9cb5adf270ea595f54e5dcb1d96778463a58ff79e714"


def load():
    path = BASE / "flights.rda"
    if not path.exists():
        with urlopen(URL, timeout=90) as response:
            raw = response.read()
        if hashlib.sha256(raw).hexdigest() != SHA:
            raise ValueError("Source has changed")
        path.write_bytes(raw)
    if hashlib.sha256(path.read_bytes()).hexdigest() != SHA:
        raise ValueError("Unexpected flights.rda checksum")
    f = pyreadr.read_r(str(path))["flights"]
    assert len(f) == 336776 and f.year.eq(2013).all()
    assert set(f.origin) == {"EWR", "JFK", "LGA"}
    assert f.hour.between(0, 23).all() and f.hour.eq(f.sched_dep_time // 100).all()
    assert f.dep_delay.notna().sum() == 328521
    return f[['month','day','origin','carrier','dest','hour','dep_delay']].copy()


@dataclass(frozen=True)
class Counts:
    scheduled: int
    known: int
    late: int
    severe: int

    @property
    def missing(self):
        return self.scheduled - self.known

    @property
    def rate(self):
        return f"{self.late / self.known:.1%}"

    @property
    def freq(self):
        return f"{self.late:,}/{self.known:,} ({self.rate})"

    @property
    def severe_rate(self):
        return f"{self.severe / self.known:.1%}"


def count(f):
    d = f.dep_delay.dropna()
    return Counts(len(f), len(d), int((d >= 15).sum()), int((d >= 60).sum()))


def at(f, origin, carrier=None):
    z = f.loc[f.origin.eq(origin)]
    return z if carrier is None else z[z.carrier.eq(carrier)]


def window(f, start, end):
    return f.loc[f.hour.ge(start) & f.hour.lt(end)]


def record(title, body):
    return dict(title=title, body=body)


def stations(f, quarter):
    network = count(f)
    by = {s: count(at(f, s)) for s in ("EWR", "JFK", "LGA")}
    e, j, l = by.values()
    rows = ' '.join(
        f"{s} had {v.freq} late, including {v.severe:,} severe, with {v.missing:,} missing."
        for s, v in by.items())
    assert sum(r.known for r in by.values()) == network.known
    if quarter == 1:
        lost = count(f[(f.month == 2) & f.day.isin([8, 9])])
        note = (f"Newark accounted for {e.late/network.late:.1%} of late departures. "
                f"On February 8–9 the three stations lacked delays for {lost.missing:,} of {lost.scheduled:,} scheduled flights, "
                f"or {lost.missing/network.missing:.1%} of all missing Q1 values. Check the status logs before interpreting that weekend.")
    elif quarter == 2:
        month = [count(f[f.month == m]) for m in [4,5,6]]
        note = (f"Newark recorded {e.severe/network.severe:.1%} of severe delays. Across the three airports the late rate climbed "
                f"from {month[0].rate} in April to {month[1].rate} in May and {month[2].rate} in June. June alone had {month[2].severe:,} severe delays.")
    elif quarter == 3:
        note = (f"JFK had the highest observed rate, but Newark logged {e.late-j.late:,} more late flights and {e.severe-j.severe:,} more severe cases. "
                f"LaGuardia had the largest share of missing delay data at {l.missing/l.scheduled:.1%} of its schedule. Compare the two leaders by shift.")
    else:
        dec = count(f[f.month == 12])
        note = (f"December supplied {dec.known/network.known:.1%} of measured flights, {dec.severe/network.severe:.1%} of severe delays and "
                f"{dec.missing/network.missing:.1%} of missing observations. A quarterly average will understate the year-end workload.")
    body = (f"Across the three New York area airports in Q{quarter} 2013, {network.known:,} of {network.scheduled:,} scheduled flights had a recorded "
            f"departure delay. Of those measured, {network.late:,} ({network.rate}) left at least 15 minutes late. "
            f"The severe subset, delayed at least 60 minutes, numbered {network.severe:,} ({network.severe_rate}). "
            f"Each station ratio reports late flights over measured flights. {rows} "
            f"Missing values total {network.missing:,} and do not establish cancellations. {note}")
    return record(f"Q{quarter} 2013 | Departure reliability at EWR, JFK and LGA", body)


def case(f,q,task,summary,structured,carrier,period):
    result = dict(id=f"flights-2013-q{q}", task=task, summary=summary, structured=structured,
                  records=[stations(f,q),carrier,period])
    for s in [summary, structured]:
        assert len(s.split()) <= 85, s
    for r in result['records']:
        print(r['title'],len(r['body'].split()),len(r['body']))
        assert 100 <= len(r['body'].split()) <= 170
    return result


def winter(f):
    e = at(f,'EWR')
    ev = at(e,'EWR','EV')
    ec, vc, uc, jc = map(count,[e,ev,at(e,'EWR','UA'),at(f,'JFK','B6')])
    routes = sorted(((code,count(y)) for code,y in ev.groupby('dest')),key=lambda t:-t[1].late)
    top = ', '.join(f"{code} {v.freq}" for code,v in routes[:3])
    carrier = record("Q1 | ExpressJet at Newark and the routes to check",
        f"From January through March 2013, ExpressJet (EV) at Newark recorded {vc.freq} departures at least 15 minutes late. "
        f"United (UA) at the same airport recorded {uc.freq}. JetBlue (B6) at JFK recorded {jc.freq}. "
        f"These fractions use flights with reported departure delays. Newark lacked {vc.missing:,} EV observations and {uc.missing:,} UA observations. "
        f"EV flew {vc.known/ec.known:.1%} of measured Newark departures and contributed {vc.late/ec.late:.1%} of its late flights. "
        f"EV logged {vc.severe:,} delays of at least an hour against United’s {uc.severe:,}. "
        f"Ranked by late departures, EV’s largest Newark destination counts were {top}. "
        f"Start with those dispatch records when reviewing routes. Differences in schedules and destinations could affect carrier comparisons.")
    w = count(window(ev,15,21))
    a,b,c,d = [count(window(ev,i,j)) for i,j in [(0,9),(15,18),(18,21),(21,24)]]
    period = record("Q1 | When to review ExpressJet turns at EWR",
        f"For ExpressJet departures scheduled at Newark in Q1 2013, group by local scheduled time. "
        f"Count a departure as late at 15 minutes and severe at 60 minutes, using only recorded delays. "
        f"Before 09:00, {a.freq} were late, including {a.severe:,} severe. "
        f"From 15:00 through 17:59 the count was {b.freq} with {b.severe:,} severe. "
        f"From 18:00 through 20:59 it was {c.freq} with {c.severe:,} severe. "
        f"From 21:00 onward it was {d.freq} with {d.severe:,} severe. "
        f"The combined 15:00–20:59 shift had {w.freq} late and {w.severe:,} severe, or {w.severe/vc.severe:.1%} of EV’s severe Newark cases. "
        f"Reconcile {w.missing:,} unmeasured flights in that shift before estimating the full workload.")
    return case(f,1,
        "Using Q1 2013 New York departure records, choose where the station team should audit aircraft turnarounds first. Give the carrier, local shift, a comparison, and a data check.",
        f"Start at Newark with ExpressJet. It accounted for {vc.late/ec.late:.1%} of Newark’s departures delayed at least 15 minutes on {vc.known/ec.known:.1%} of measured flights. "
        f"Review turns for departures scheduled from 15:00 through 20:59 local first. Of {w.known:,} measured departures, {w.late:,} were late and {w.severe:,} lost at least an hour. "
        f"Check the {w.missing:,} missing shift outcomes against dispatch logs before drawing conclusions about turnaround performance.",
        f"Q1 2013 priority = Newark ExpressJet turnaround audit | Local schedule = 15:00–20:59 | "
        f"Station share = {vc.late/ec.late:.1%} of late departures on {vc.known/ec.known:.1%} of measured flights | "
        f"Shift delays ≥15 min = {w.freq} | ≥60 min = {w.severe:,} | Check = reconcile {w.missing:,} missing shift outcomes with dispatch logs.",
        carrier,period)


def spring(f):
    w = window(at(f,'EWR'),15,21)
    wc,ev,ua,wn = map(count,[w,at(w,'EWR','EV'),at(w,'EWR','UA'),at(w,'EWR','WN')])
    subset = count(w[w.carrier.isin(['EV','UA'])])
    share = f"{subset.late/wc.late:.1%}"
    carrier = record("Q2 | Which Newark carriers need shared recovery coverage?",
        f"Among Newark departures scheduled 15:00–20:59 local in April–June 2013, {wc.freq} measured flights left at least 15 minutes late. "
        f"ExpressJet (EV) recorded {ev.freq}, United (UA) {ua.freq} and Southwest (WN) {wn.freq}. "
        f"Together EV and UA accounted for {subset.late:,} of {wc.late:,} late departures ({share}). "
        f"Their late counts differed by only {ev.late-ua.late:,}, yet EV had {ev.severe:,} delays of an hour or more ({ev.severe_rate} of measured EV flights), "
        f"against UA’s {ua.severe:,} ({ua.severe_rate}). Rates exclude unreported departure delays. "
        f"Of the {wc.missing:,} missing values in this window, {ev.missing:,} belonged to EV and {ua.missing:,} to UA. "
        f"Check EV’s reporting coverage alongside any operational review.")
    a,b,c,d = [count(window(f,i,j)) for i,j in [(0,9),(15,18),(18,21),(21,24)]]
    months = ', '.join(f"{name} {count(w[w.month==month]).freq}" for month,name in [(4,'April'),(5,'May'),(6,'June')])
    june = count(w[w.month==6])
    period = record("Q2 | Evening coverage and the June workload",
        f"For Q2 2013 at EWR, JFK and LGA, compare flights leaving at least 15 minutes late against those with a recorded departure delay. "
        f"Scheduled local departures before 09:00 had {a.freq} late. "
        f"From 15:00 through 17:59 the count reached {b.freq}, then {c.freq} between 18:00 and 20:59. "
        f"From 21:00 onward the rate remained high at {d.freq} but the late count was smaller. "
        f"Within the combined 15:00–20:59 window, Newark’s monthly results were {months}. "
        f"June also accounted for {june.severe:,} of {wc.severe:,} Newark delays of at least an hour in this window. "
        f"June’s {june.missing:,} missing outcomes warrant a separate check before scheduling extra coverage.")
    return case(f,2,
        "Plan a shared recovery shift using April–June 2013 New York departure data. Recommend a station, local time range and airline partners. Decide which carrier gets first access when long delays compete for help.",
        f"Test a 15:00–20:59 local recovery shift at Newark with ExpressJet and United. Together they accounted for {share} of the shift’s {wc.late:,} measured departures delayed at least 15 minutes. "
        f"Give ExpressJet first access for hour-long delays ({ev.severe:,} versus United’s {ua.severe:,}). "
        f"Test staffing against June’s workload, when {june.rate} of measured Newark departures in this window were late. Check ExpressJet’s {ev.missing:,} missing shift outcomes.",
        f"Q2 2013 pilot = Newark, 15:00–20:59 local | Partners = ExpressJet and United, {share} of {wc.late:,} recorded shift delays ≥15 min | "
        f"Priority for delays ≥60 min = ExpressJet ({ev.severe:,}) ahead of United ({ua.severe:,}) | June shift late rate = {june.rate} | Verify = {ev.missing:,} missing ExpressJet outcomes.",
        carrier,period)


def summer(f):
    j = at(f,'JFK')
    b6 = at(j,'JFK','B6')
    eve = window(j,18,24)
    w = window(b6,18,24)
    bc, ec, wc, dc = map(count,[b6,eve,w,at(eve,'JFK','DL')])
    routes = sorted(((code,count(y)) for code,y in w.groupby('dest')),key=lambda t:-t[1].late)
    top = ', '.join(f"{code} {v.freq}" for code,v in routes[:3])
    assert [t[0] for t in routes[:2]]==['MCO','SJU']
    carrier = record("Q3 | JetBlue’s evening destinations from JFK",
        f"JetBlue (B6) recorded {bc.freq} departures at least 15 minutes late at JFK in July–September 2013, across all hours. "
        f"Of JFK flights scheduled from 18:00 local through 23:59, JetBlue accounted for {wc.late:,} of the airport’s {ec.late:,} late departures "
        f"({wc.late/ec.late:.1%}). Its evening rate was {wc.freq} compared with Delta’s {dc.freq}. "
        f"Only flights with measured departure delays enter these ratios. JetBlue lacked {wc.missing:,} evening outcomes. "
        f"Ranked by number of late evening departures on JetBlue, the top destinations were {top}. "
        f"Orlando (MCO) recorded {routes[0][1].severe:,} delays of at least an hour and San Juan (SJU) had {routes[1][1].severe:,}. "
        f"Use the route counts to select flights for review.")
    a,b,c = [count(window(b6,i,j)) for i,j in [(0,9),(18,21),(21,24)]]
    jul,aug,sep = [count(w[w.month==m]) for m in [7,8,9]]
    period = record("Q3 | JetBlue’s last flights and the July peak",
        f"Group JFK’s Q3 2013 JetBlue flights by scheduled local departure time and exclude flights without recorded departure delay. "
        f"Before 09:00, {a.freq} departed at least 15 minutes late. "
        f"From 18:00 through 20:59 the result was {b.freq} with {b.severe:,} delays of at least an hour. "
        f"From 21:00 through 23:59 it was {c.freq} with {c.severe:,} hour-plus delays. "
        f"Even with {b.known-c.known:,} fewer measured flights, the later window had {c.severe-b.severe:,} more hour-plus delays. "
        f"Across both evening windows, July had {jul.freq} late, August {aug.freq} and September {sep.freq}. "
        f"July alone contributed {jul.severe:,} of {wc.severe:,} evening delays lasting at least an hour, making that month a useful staffing test.")
    return case(f,3,
        "Use Q3 2013 data to prioritize JetBlue’s JFK evening recovery coverage. Identify when support should remain on duty, which destinations to review and whether July is representative of the quarter.",
        f"Keep JetBlue’s JFK recovery desk staffed through the last scheduled departures. The 21:00–23:59 group had {c.severe:,} delays of at least an hour versus {b.severe:,} at 18:00–20:59 despite {b.known-c.known:,} fewer measured flights. "
        f"Review Orlando and San Juan first by evening late count. Use July as a peak scenario. Among measured departures scheduled after 17:59, {jul.rate} left at least 15 minutes late in July versus {sep.rate} in September.",
        f"Q3 2013 = JetBlue at JFK | Keep recovery desk open = through 23:59 local schedule | "
        f"Delays ≥60 min = {c.severe:,} from 21:00 versus {b.severe:,} at 18:00–20:59 on {b.known-c.known:,} fewer measured flights | "
        f"Top evening routes by late count = Orlando, San Juan | Peak case = July ({jul.rate} ≥15 min late from 18:00 versus September’s {sep.rate}).",
        carrier,period)


def autumn(f):
    e = at(f,'EWR')
    dec = f[f.month==12]
    d = at(dec,'EWR')
    span = window(e,15,21)
    w = window(d,15,21)
    dc,jc,lc = [count(at(dec,s)) for s in ['EWR','JFK','LGA']]
    ua,ev = [count(at(d,'EWR',code)) for code in ['UA','EV']]
    u,v = [count(at(w,'EWR',code)) for code in ['UA','EV']]
    carrier = record("Q4 | December’s Newark workload by airline",
        f"In December 2013, Newark recorded {dc.freq} departures at least 15 minutes late versus {jc.freq} at JFK and {lc.freq} at LaGuardia. "
        f"Ratios use only flights with recorded departure delays. At Newark, United (UA) had {ua.freq} late for the full month, "
        f"while ExpressJet (EV) had {ev.freq}. Among flights scheduled at Newark from 15:00 through 20:59 local, United logged {u.freq} late, including "
        f"{u.severe:,} delays of at least 60 minutes. ExpressJet recorded {v.freq} late, including {v.severe:,} lasting at least 60 minutes. "
        f"ExpressJet also lacked {v.missing:,} delay observations during those hours compared with United’s {u.missing:,}. "
        f"The two airlines rank differently by late volume and severe delay volume.")
    oct_c,nov_c,dec_c = [count(span[span.month==m]) for m in [10,11,12]]
    a,b = [count(window(d,i,j)) for i,j in [(15,18),(18,21)]]
    period = record("Q4 | December surge by scheduled departure time",
        f"At Newark in Q4 2013, compare departures scheduled for 15:00–20:59 local month by month. "
        f"Of flights with known departure delays, {oct_c.freq} left at least 15 minutes late in October and {nov_c.freq} in November. "
        f"December rose to {dec_c.freq}, including {dec_c.severe:,} departures delayed at least an hour compared with {nov_c.severe:,} in November. "
        f"December also had {dec_c.missing:,} missing outcomes against {nov_c.missing:,} in November. "
        f"Splitting the December shift, 15:00–17:59 had {a.freq} late and {a.severe:,} hour-plus delays. "
        f"The 18:00–20:59 window had {b.freq} late and {b.severe:,} hour-plus delays. "
        f"Have staff ready to send delay notifications by 15:00 and retain a supervisor to handle longer disruptions through the evening.")
    return case(f,4,
        "Use the final quarter of 2013 to plan December departure support at Newark. Compare the afternoon and evening workload with November, then prioritize airlines separately for delay notifications and severe disruptions.",
        f"Plan extra coverage at Newark for December departures scheduled 15:00–20:59 local. Among measured flights, {dec_c.rate} left at least 15 minutes late versus {nov_c.rate} in November. "
        f"Start delay notifications with United ({u.late:,} late versus ExpressJet’s {v.late:,}). Give ExpressJet priority for disruptions of an hour or more ({v.severe:,} versus United’s {u.severe:,}). "
        f"Keep support through the evening and verify ExpressJet’s {v.missing:,} missing December shift outcomes.",
        f"Q4 2013 plan = Newark, December 15:00–20:59 local | Measured ≥15 min late = {dec_c.rate} versus {nov_c.rate} in November | "
        f"Notify first = United ({u.late:,} late versus ExpressJet’s {v.late:,}) | Escalate ≥60 min first = ExpressJet ({v.severe:,} versus United’s {u.severe:,}) | "
        f"Check = {v.missing:,} missing ExpressJet shift outcomes.",
        carrier,period)


def main():
    f = load()
    quarters = list(f.groupby((f.month - 1)//3 + 1))
    assert [len(y) for _,y in quarters] == [80789,85369,86326,84292]
    cases = [build(g) for build,(_,g) in zip([winter,spring,summer,autumn],quarters,strict=True)]
    (BASE / "cases.json").write_text(json.dumps(cases,indent=2,ensure_ascii=False)+'\n',encoding='utf-8')


if __name__=="__main__":
    main()
