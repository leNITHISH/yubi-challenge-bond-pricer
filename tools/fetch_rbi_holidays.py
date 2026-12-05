"""Fetch the RBI Mumbai holiday list and write it as the calendar CSV.

Usage (from the repo root, standard library only):
    python3 -I tools/fetch_rbi_holidays.py 2020 2021 2022 2023 2024 2025 2026 \
        > data/calendars/in-mumbai-holidays.csv

Source: RBI Holiday Matrix (https://rbi.org.in/Scripts/HolidayMatrixDisplay.aspx),
regional office Mumbai, all months. Weekly offs (Sundays, 2nd and 4th Saturdays)
are not listed there; they live in data/calendars/in-mumbai.json.
"""

import csv
import html
import http.cookiejar
import re
import sys
import time
import urllib.parse
import urllib.request

URL = "https://rbi.org.in/Scripts/HolidayMatrixDisplay.aspx"
MUMBAI = "28"
MONTHS = ["January", "February", "March", "April", "May", "June", "July",
          "August", "September", "October", "November", "December"]
KINDS = {"•": "ni_act", "▲": "ni_act_and_rtgs", "■": "closing_of_accounts"}
HIDDEN = ["__EVENTTARGET", "__EVENTARGUMENT", "__VIEWSTATE", "__VIEWSTATEGENERATOR", "__EVENTVALIDATION"]


def hidden(name, page):
    m = re.search(r'name="%s" id="%s" value="([^"]*)"' % (name, name), page)
    return m.group(1) if m else ""


def tokens(page):
    page = re.sub(r"<(script|style).*?</\1>", "", page, flags=re.S)
    text = html.unescape(re.sub(r"<[^>]+>", "|", page))
    return [s.strip() for s in re.sub(r"\s+", " ", text).split("|") if s.strip()]


def parse(page):
    toks = tokens(page)
    i = next(k for k, s in enumerate(toks) if s.startswith("Mumbai regional office holiday list for the year"))
    year = int(toks[i].split()[-1])
    end = next(k for k in range(i, len(toks)) if toks[k].startswith("All scheduled"))
    k = next(k for k in range(i, end) if toks[k] in MONTHS)  # skip the legend
    month, rows = None, []
    while k < end:
        if toks[k] in MONTHS:
            month = MONTHS.index(toks[k]) + 1
            k += 1
            continue
        day, name, marker = int(toks[k]), toks[k + 1], toks[k + 2]
        if marker not in KINDS:
            raise ValueError(f"{year}: unexpected marker {marker!r} near {toks[k:k + 4]}")
        rows.append([f"{year:04d}-{month:02d}-{day:02d}", name, KINDS[marker]])
        k += 4  # day, name, marker, marker description
    return year, rows


def main():
    jar = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    opener.addheaders = [("User-Agent", "Mozilla/5.0 (X11; Linux x86_64)")]
    page = opener.open(URL, timeout=40).read().decode("utf-8", "replace")
    out = csv.writer(sys.stdout, lineterminator="\n")
    out.writerow(["date", "name", "kind"])
    for year in sorted(sys.argv[1:]):
        form = {k: hidden(k, page) for k in HIDDEN}
        form.update({"drRegionalOffice": MUMBAI, "drMonth": "0", "drYear": year, "btnGo": "GO"})
        page = opener.open(URL, data=urllib.parse.urlencode(form).encode(), timeout=60).read().decode("utf-8", "replace")
        got_year, rows = parse(page)
        if str(got_year) != year:
            raise ValueError(f"asked for {year}, page shows {got_year}")
        out.writerows(rows)
        print(f"{year}: {len(rows)} holidays", file=sys.stderr)
        time.sleep(2)


if __name__ == "__main__":
    main()
