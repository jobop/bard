# Olist Brazil quarterly operations analysis

## Source and reuse

Olist, [Brazilian E-Commerce Public Dataset by Olist](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce), Kaggle version 2, updated 2021-10-01. Olist describes the source as anonymized commercial records of real marketplace orders in Brazil. The [Kaggle metadata](https://www.kaggle.com/api/v1/datasets/view/olistbr/brazilian-ecommerce) lists [CC BY-NC-SA 4.0](https://creativecommons.org/licenses/by-nc-sa/4.0/). Changes include filtering, aggregating, translating category labels and analyzing operations. Where applicable, the derived data are shared under that same license. The case files contain only aggregate observations and original editorial judgments.

Download URL https://www.kaggle.com/api/v1/datasets/download/olistbr/brazilian-ecommerce

ZIP SHA-256 `967e41e04fc306fe604e2a693f488995a8b41e5047418f8a5c8e4abd6deca784` (44,717,580 bytes).

## Reproduction

Tested with Python 3.12 and pandas 2.2.3. Save the archive outside the source tree. Running the script regenerates `cases.json` next to the script and verifies the source checksum, cohort sizes, selected comparisons and word counts. Analyst notes, recommendations and structured handoffs were written after analyzing the aggregates. Their wording is preserved in the script.

```bash
curl -fL 'https://www.kaggle.com/api/v1/datasets/download/olistbr/brazilian-ecommerce' -o /tmp/olist.zip
python compute.py /tmp/olist.zip
```

## Population and units

Purchase dates are the calendar dates as recorded. Each qualifying order falls in exactly one calendar quarter from 2017-07-01 through 2018-06-30 inclusive, even when it arrived later. Limit orders to status `delivered` with valid purchase, estimated and actual delivery dates. Four delivered orders lacked actual dates. This gives 69,764 observations among 99,441 source orders. Results describe this Olist sample only.

| Purchase period | Delivered | Included | Late | At least seven days late |
| --- | ---: | ---: | ---: | ---: |
| Q3 2017 | 12,215 | 12,215 | 412 | 205 |
| Q4 2017 | 17,280 | 17,279 | 1,502 | 799 |
| Q1 2018 | 20,627 | 20,627 | 2,657 | 1,493 |
| Q2 2018 | 19,646 | 19,643 | 820 | 388 |

- Late means the actual delivery date exceeded the estimated delivery date. Count same-day arrivals as on time. Divide late orders by included orders in the relevant group. Quoted and actual delivery times count calendar days since purchase. The 90th percentile uses linear interpolation.
- Handoff time runs from purchase to the recorded delivery to the carrier. Transit runs from that event to customer delivery. Omit 11 Q3 2017 orders with missing or inconsistent carrier dates only from stage durations. All stage comparisons reported have complete dates. Stage medians need not sum to the overall median. These comparisons identify where to investigate. They cannot establish causes.
- Join customer state via the order’s customer key. Count orders once after aggregating items by order. Join each product to its category and the supplied English translation. Group missing or unmapped labels as unclassified and count orders spanning multiple labels as mixed. Select the category with greatest total merchandise value on late orders. States and comparison categories were selected editorially. A late order may appear in all three analyses.
- Sum item prices and freight separately in centavos. Report totals rounded to the nearest Brazilian real (R$), and percentages to one decimal. Late merchandise value measures the price of goods on late orders. No financial loss, refund or causal impact is assumed.
