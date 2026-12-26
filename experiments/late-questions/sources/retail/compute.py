"""Recreate four aggregate Olist operations briefs. See provenance.md."""
import hashlib
import json
from pathlib import Path
import sys
from zipfile import ZipFile

import pandas as pd

ROOT = Path(__file__).resolve().parent
SHA256 = '967e41e04fc306fe604e2a693f488995a8b41e5047418f8a5c8e4abd6deca784'
URL = 'https://www.kaggle.com/api/v1/datasets/download/olistbr/brazilian-ecommerce'


def load_orders(path):
    if hashlib.sha256(path.read_bytes()).hexdigest() != SHA256:
        raise ValueError('Use the Olist archive identified in provenance.md')
    with ZipFile(path) as z:
        def read(name, cols):
            with z.open(f'olist_{name}_dataset.csv') as src:
                return pd.read_csv(src, usecols=cols.split())

        o = read('orders', 'order_id customer_id order_status order_purchase_timestamp '
                 'order_delivered_customer_date order_delivered_carrier_date order_estimated_delivery_date')
        assert len(o) == o.order_id.nunique() == 99441
        customers = read('customers', 'customer_id customer_state')
        items = read('order_items', 'order_id product_id price freight_value')
        products = read('products', 'product_id product_category_name')
        with z.open('product_category_name_translation.csv') as src:
            translation = pd.read_csv(src)

    o = o.rename(columns={'order_purchase_timestamp': 'purchase', 'order_delivered_customer_date': 'delivery',
                          'order_delivered_carrier_date': 'carrier', 'order_estimated_delivery_date': 'estimate'})
    for field in ('purchase', 'delivery', 'carrier', 'estimate'):
        o[field] = pd.to_datetime(o[field]).dt.normalize()
    o = o.loc[(o.purchase >= '2017-07-01') & (o.purchase < '2018-07-01') &
              (o.order_status == 'delivered')].copy()
    o['quarter'] = o.purchase.dt.to_period('Q').astype(str)
    assert o.groupby('quarter').size().tolist() == [12215, 17280, 20627, 19646]
    o = o.dropna(subset=['delivery', 'estimate'])
    assert o.groupby('quarter').size().tolist() == [12215, 17279, 20627, 19643]
    o['month'] = o.purchase.dt.month
    o['days'] = (o.delivery - o.purchase).dt.days
    o['quoted'] = (o.estimate - o.purchase).dt.days
    o['slip'] = (o.delivery - o.estimate).dt.days
    o['late'] = o.slip > 0
    o['week'] = o.slip >= 7
    valid = o.carrier.between(o.purchase, o.delivery)
    assert (~valid).sum() == 11
    o['handoff'] = (o.carrier - o.purchase).dt.days.where(valid)
    o['transit'] = (o.delivery - o.carrier).dt.days.where(valid)

    items = items.merge(products, how='left', on='product_id', validate='m:1').merge(
        translation, how='left', on='product_category_name', validate='m:1')
    items['group'] = items.product_category_name_english.fillna('unclassified')
    for field in ('price', 'freight_value'):
        items[field] = (100 * items[field]).round().astype('int64')
    baskets = items.groupby('order_id').agg(
        units=('price','size'), cents=('price','sum'), freight=('freight_value','sum'),
        category=('group','first'), groups=('group','nunique'))
    baskets.loc[baskets.groups > 1,'category'] = 'mixed'
    o = o.merge(customers, how='left', on='customer_id', validate='1:1')
    o = o.merge(baskets, how='left', on='order_id', validate='1:1')
    assert o[['customer_state','category','cents','freight']].notna().all().all()
    return o


def money(cents):
    return f'R${(int(cents) + 50) // 100:,}'


def late_value(df):
    return money(df.loc[df.late, 'cents'].sum())


def fraction(df):
    return f'{df.late.sum():,} of {len(df):,} ({df.late.mean():.1%})'


def series(df, field, statistic):
    return ', '.join(f'{x:g}' for x in df.groupby('month')[field].agg(statistic))


def stages(df):
    assert df.handoff.notna().all()
    late, timely = df[df.late], df[~df.late]
    return (f'Median time from purchase to carrier handoff was {late.handoff.median():g} days '
            f'for late orders and {timely.handoff.median():g} for on-time orders. '
            f'From handoff to delivery, the corresponding medians were {late.transit.median():g} '
            f'and {timely.transit.median():g} days.')


SETTINGS = {
    '2017Q3': ('July, August and September', 'BA', 'Bahia', 'health_beauty', 'Health and beauty',
               [('SP','São Paulo'),('RJ','Rio de Janeiro'),('PE','Pernambuco')],
               [('sports_leisure','Sports and leisure'), ('bed_bath_table','Bed, bath and table')]),
    '2017Q4': ('October, November and December', 'RJ', 'Rio de Janeiro', 'bed_bath_table', 'Bed, bath and table',
               [('SP','São Paulo'),('MG','Minas Gerais'),('BA','Bahia')],
               [('furniture_decor','Furniture and decor'),('toys','Toys')]),
    '2018Q1': ('January, February and March', 'RJ', 'Rio de Janeiro', 'watches_gifts', 'Watches and gifts',
               [('SP','São Paulo'),('MG','Minas Gerais'),('CE','Ceará')],
               [('bed_bath_table','Bed, bath and table'),('sports_leisure','Sports and leisure')]),
    '2018Q2': ('April, May and June', 'BA', 'Bahia', 'health_beauty', 'Health and beauty',
               [('SP','São Paulo'),('RJ','Rio de Janeiro'),('MG','Minas Gerais')],
               [('watches_gifts','Watches and gifts'),('bed_bath_table','Bed, bath and table')]),
}


def records(q, df, notes):
    months, code, state, group, name, peers, categories = SETTINGS[q]
    place = df[df.customer_state == code]
    product = df[df.category == group]
    assert df[df.late].groupby('category').cents.sum().idxmax() == group
    month_stats = ' / '.join(fraction(s) for _, s in df.groupby('month'))
    state_stats = '. '.join(f'{n} had {fraction(df[df.customer_state == k])}' for k,n in peers)
    cat_stats = ' '.join(f'{n} had {fraction(s)} late, worth {late_value(s)}.'
                         for k,n in categories for s in [df[df.category == k]])
    label = f'{q[4:]} {q[:4]}'
    return [
        dict(title=f'{label} | Purchase volume and delivery estimates',
             body=f'Olist recorded {len(df):,} delivered orders with usable dates for purchases in {label}. '
                  f'{df.late.sum():,} ({df.late.mean():.1%}) arrived after the estimated calendar date. '
                  f'Of these, {df.week.sum():,} were at least seven days late. The median delay among late orders was '
                  f'{df.loc[df.late,"slip"].median():g} days. For {months}, respectively, '
                  f'the late counts and rates were {month_stats}. '
                  f'Median time from purchase to the estimated date was {series(df,"quoted","median")} days in month order. '
                  f'Actual delivery took a median of {series(df,"days","median")} days. '
                  f'The monthly 90th percentiles for actual delivery were {series(df,"days",lambda s:s.quantile(.9))} days. '
                  f'{notes[0]}'),
        dict(title=f'{label} | Delivery performance by customer state',
             body=f'Among delivered orders purchased in {label}, {state} accounted for {len(place)/len(df):.1%} '
                  f'of orders and {place.late.sum()/df.late.sum():.1%} of late deliveries. '
                  f'In that state, {fraction(place)} arrived late, including {place.week.sum()} at least a week late. '
                  f'{state_stats}. These comparisons count late orders against all qualifying orders in each state. '
                  f'In {state}, monthly late counts were {series(place,"late","sum")} '
                  f'for {months}, respectively. {stages(place)} {notes[1]}'),
        dict(title=f'{label} | Merchandise value and category mix',
             body=f'The {label} purchase cohort contained {df.units.sum():,} items worth {money(df.cents.sum())} '
                  f'plus {money(df.freight.sum())} in freight. Merchandise on late orders totaled {late_value(df)}, '
                  f'excluding freight. {name} led all categories by that measure at {late_value(product)} '
                  f'({product.loc[product.late,"cents"].sum()/df.loc[df.late,"cents"].sum():.1%} of the total). '
                  f'In this category, {fraction(product)} orders arrived late, including {product.week.sum()} '
                  f'by at least a week. Monthly late counts were {series(product,"late","sum")} '
                  f'for {months}, respectively. {cat_stats} '
                  f'Each order counts once, with mixed baskets grouped separately. '
                  f'{notes[2]}')
    ]


def briefs(q, df):
    months, code, state, group, name, peers, categories = SETTINGS[q]
    place = df[df.customer_state == code]
    product = df[df.category == group]
    overlap = product[product.customer_state == code]
    last = product[product.month == product.month.max()]
    if q == '2017Q3':
        task = ('Advise Olist’s category managers where to start reducing delays on valuable merchandise '
                'purchased in Q3 2017. Weigh the size of the problem against order volume and specify a first check.')
        summary = ('Start with health and beauty. For Q3 purchases, it accounted for R$10,054 of the R$62,042 in merchandise on late orders, '
                   'more than any other category. Its late rate reached 5.1% against 3.4% overall. '
                   'September purchases accounted for 26 of its 49 misses. Review tracking histories for that group first. '
                   'Median time after carrier handoff was 24 days on late orders versus six on timely ones.')
        structured = ('Q3 2017 priority | Health and beauty, the largest category by late merchandise value\n'
                      'Exposure | R$10,054 of R$62,042 across all categories\n'
                      'Late rate | 5.1% in category versus 3.4% overall\n'
                      'First review | Trace the 26 September purchases among 49 late orders\n'
                      'Diagnostic | Median carrier handoff to arrival took 24 days for late orders and six for timely ones')
        notes = ('September had 43 fewer purchases than August but 60 more late deliveries.',
                 'The median estimate for Bahia shortened from 31 days in August to 27 in September.',
                 'For health and beauty specifically, ' + stages(product).replace('Median', 'median', 1))
        assert (len(last), last.late.sum()) == (355, 26)
        assert place.groupby('month').quoted.median().tolist() == [32,31,27]
    elif q == '2017Q4':
        task = ('Choose a destination for Olist’s next peak-season capacity review using Q4 2017 purchases. '
                'Explain when to intervene, which shipments to sample and which part of delivery to examine.')
        summary = ('Review carrier capacity in Rio de Janeiro state before the next November peak. '
                   'Rio had 487 late orders on 2,412 purchases, compared with 330 on 6,916 in São Paulo. '
                   'November alone contributed 263 of Rio’s misses. Trace the 81 late bed, bath and table orders in Rio. '
                   'Across the state, median transit took 29 days on late orders versus nine on timely ones.')
        structured = ('Planning decision | Review Rio de Janeiro carrier capacity before November\n'
                      'Q4 2017 comparison | Rio had 487 late orders on 2,412 purchases. São Paulo had 330 on 6,916\n'
                      'Peak | November purchases accounted for 263 Rio misses\n'
                      'Audit sample | 81 late bed, bath and table orders in Rio state\n'
                      'Transit benchmark | Median of 29 days for late Rio shipments versus nine for timely ones')
        notes = ('October and November had the same median estimate while the late rate nearly tripled.',
                 'In November alone, 263 of 1,012 Rio purchases missed their estimates.',
                 f'{state} accounted for {overlap.late.sum()} late orders among {len(overlap)} purchases in the leading category.')
        assert (len(overlap),overlap.late.sum()) == (311,81)
        assert len(place[place.month == 11]) == 1012
    elif q == '2018Q1':
        task = ('Brief Olist’s delivery planning team on Q1 2018. Decide whether estimated dates warrant review, '
                'identify a pilot market and propose a way to tell if service actually improves.')
        summary = ('Test revised delivery estimates in Rio de Janeiro state first. It had 708 late orders, 503 by at least a week. '
                   'Nationally, the median estimate shrank from 26 days in January to 22 in March while the 90th percentile '
                   'for actual delivery rose from 25 to 32 days. Track both metrics alongside the late rate so longer estimates '
                   'alone cannot pass for faster service.')
        structured = ('Q1 2018 decision | Pilot revised delivery estimates in Rio de Janeiro state\n'
                      'Severity | 708 late orders in Rio, including 503 at least a week late\n'
                      'National median estimate | 26 days in January and 22 in March\n'
                      'National 90th percentile for actual delivery | 25 days in January and 32 in March\n'
                      'Service check | Monitor both measures alongside late rates to distinguish faster service from longer estimates')
        notes = ('March had 66 fewer purchases than January and 925 more late deliveries.',
                 'February and March accounted for 597 of the state’s misses.',
                 f'{state} accounted for {overlap.late.sum()} late orders among {len(overlap)} purchases in the leading category.')
        assert place.loc[place.month >= 2,'late'].sum() == 597
    else:
        task = ('Recommend where Olist should investigate transit delays after Q2 2018. Compare states fairly '
                'and assess whether June’s results justify closing the investigation.')
        summary = ('Keep Bahia under review despite June’s national late rate of 1.2%. Bahia recorded 98 late orders on '
                   '651 purchases in Q2, close to Rio de Janeiro’s 104 on 2,330. Median time to handoff was two days for both '
                   'late and timely Bahia orders. Review carrier tracking events. Median transit took 29 days versus 14, '
                   'and June’s longer national estimates complicate the comparison.')
        structured = ('Q2 2018 decision | Audit carrier tracking events after handoff for Bahia orders\n'
                      'Scale | 98 late orders on 651 purchases in Bahia versus 104 on 2,330 in Rio de Janeiro state\n'
                      'Median handoff | Two days for both late and timely Bahia orders\n'
                      'Median transit | 29 days for late orders versus 14 for timely ones\n'
                      'June caveat | National late rate fell to 1.2% as estimates lengthened')
        notes = ('From May to June the median estimate lengthened by six days while actual median delivery improved by one.',
                 'Even in June, 11 of 198 Bahia orders arrived late.',
                 f'{state} accounted for {overlap.late.sum()} late orders among {len(overlap)} purchases in the leading category.')
        assert len(place[place.month == 6]) == 198
    return dict(id='retail-' + q.lower(), task=task, summary=summary, structured=structured,
                records=records(q,df,notes))


if __name__ == '__main__':
    path = Path(sys.argv[1]) if len(sys.argv) > 1 else ROOT / 'olist.zip'
    orders = load_orders(path)
    cases = [briefs(q, df) for q,df in orders.groupby('quarter')]
    assert len(cases) == 4
    for case in cases:
        for key in ('summary','structured'):
            assert len(case[key].split()) <= 85
        assert len(case['records']) == 3
        for record in case['records']:
            assert 100 <= len(record['body'].split()) <= 170
    (ROOT / 'cases.json').write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n', encoding='utf-8')
