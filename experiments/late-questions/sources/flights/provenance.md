# New York area flight operations in 2013

## Source

Hadley Wickham and Posit Software, *nycflights13*, development version 1.0.2.9000. The [package metadata](https://raw.githubusercontent.com/tidyverse/nycflights13/main/DESCRIPTION) declares CC0. The [data dictionary](https://raw.githubusercontent.com/tidyverse/nycflights13/main/man/flights.Rd) credits RITA, U.S. Bureau of Transportation Statistics, [on-time performance data](https://www.transtats.bts.gov/DL_SelectFields.asp?Table_ID=236). The [airlines lookup](https://nycflights13.tidyverse.org/reference/airlines.html) identifies the carriers.

- Downloaded file [flights.rda](https://raw.githubusercontent.com/tidyverse/nycflights13/main/data/flights.rda)
- SHA-256 `30252b3d787e832c1f7c9cb5adf270ea595f54e5dcb1d96778463a58ff79e714`

## Reproduction

Run from this folder with Python 3.12. The script uses local dependencies if available. It downloads the R data file if absent, verifies its digest and regenerates `cases.json`. The branch URL may change, so the script rejects other file versions.

```sh
python -m pip install --target ./deps pandas==2.2.3 pyreadr==0.5.9 narwhals==2.31.0
python compute.py
```

## Method

Use one observation per scheduled departure from Newark (EWR), Kennedy (JFK) or LaGuardia (LGA) in the source. Include all 336,776 rows. Split on source month into four disjoint calendar quarters of 80,789, 85,369, 86,326 and 84,292 flights. Within each quarter compare airports, focus on selected carriers or routes, and examine scheduled local departure windows. Each of the three records describes a view of the same quarter and totals must not be added across views.

Use signed departure delay in minutes. Rates divide counts delayed by at least 15 minutes or by at least 60 minutes by flights with a reported delay, including early and on-time departures. Severe cases are a subset of late cases. Across all quarters, 328,521 flights have measured delays. Report missing observations separately without inferring cancellation status. No arrival filter or imputation is applied. Shares of missing observations use the stated scheduled or missing totals. Compute with unrounded counts, then round percentages to one decimal place.

Time windows use the scheduled departure hour at origin, including the lower hour and excluding the next hour after the stated end. Rank routes by counts of late flights within the stated airport, carrier and hours. The reviews prioritize observed operational volume and severity. Differences in schedules, routes, weather and missing data may affect comparisons. The recommendations are historical planning exercises. The data cannot show why a delay occurred, how many passengers it affected or how a proposed intervention would perform.
