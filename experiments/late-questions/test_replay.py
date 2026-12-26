"""Offline checks of case isolation, inputs, assignment, budgets and printed counts."""
import unittest
from collections import Counter
from datetime import datetime

import cross
import readers
import score
import sensitivity
import whole
import within
from handoff import ARMS, read


class Replay(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.rows=score.audit()
        cls.report=score.summary(cls.rows)

    def test_seal(self):
        ledger=read('data/ledger.json')
        instants=[datetime.fromisoformat(r['utc']) for r in ledger]
        self.assertEqual(instants,sorted(instants))
        events=[r['event'] for r in ledger]
        self.assertEqual([r for r in events if r in
                          ('frozen_materials','intake_verified','questions_and_key','metric','collected')],
                         ['frozen_materials','intake_verified','questions_and_key','metric','collected'])
        self.assertEqual(read('results/freeze.json')['sessions'],read('results/retrieval.json')['sessions'])

    def test_no_cross_arm_packets(self):
        groups, key=readers.assignment()
        self.assertEqual(len(groups),11)
        self.assertEqual(len(key),300)
        for batch in groups.values():
            self.assertEqual(len({p['case'] for p in batch}),len(batch))
        for row in self.rows:
            if row['arm']=='excerpt':
                self.assertLessEqual(row['words'],85)

    def test_main(self):
        for group,n,counts in [('stakeholder',17,[11,11,3,16,16]),
                               ('absent',7,[5,7,5,4,3]),('probe',36,[12,11,12,25,36])]:
            items=self.report[group]
            self.assertEqual([items[a]['n'] for a in ARMS],[n]*5)
            self.assertEqual([items[a]['correct'] for a in ARMS],counts)
        self.assertEqual(self.report['probe']['lookup']['vs_brief'],[13,0])
        self.assertEqual(self.report['stakeholder']['lookup']['vs_brief'],[5,0])
        self.assertEqual(self.report['stakeholder']['excerpt']['vs_brief'],[2,10])

    def test_record_choices(self):
        r=sensitivity.evaluate()
        self.assertEqual(r,read("results/choices_audit.json"))
        g=[x for x in r if x["group"]=="probe"]
        self.assertEqual([sum(x["correct"][i] for x in g) for i in range(3)],[20,21,19])
        self.assertEqual([sum(str(x[k])==x["source"] for x in g) for k in ("lexical","choice")],[20,34])
        self.assertEqual(sum(x["correct"][x["choice"]] for x in g),36)

    def test_matrix(self):
        rows=cross.score()
        self.assertEqual(rows,read('results/window_matrix.json'))
        self.assertEqual(len({(x['target'],x['asked']) for x in rows}),108)
        self.assertEqual(set(Counter(x['asked'] for x in rows).values()),{3})
        self.assertEqual([sum(x['exact'] for x in rows if (x['target']==x['asked'])==k)
                          for k in (True,False)],[30,0])

    def test_same_source(self):
        w=within.score()
        self.assertEqual(w,read('results/within.json'))
        transitions=Counter()
        for a,b in zip(w[::2],w[1::2],strict=True):
            self.assertEqual((a['words'],a['id']),(b['words'],b['id']))
            if not a['changed']:
                self.assertEqual(a['reply'],b['reply'])
            transitions[a['exact'],b['exact']]+=1
        self.assertEqual(transitions,{(1,1):12,(0,1):12,(0,0):12})
        self.assertEqual(sum(x["changed"] for x in w[::2]),22)
        self.assertEqual(sum(x["words"] for x in w[::2]),2172)
        self.assertEqual(whole.score(),read('results/whole.json'))
        self.assertEqual(sum(x["exact"] for x in whole.score()),36)


if __name__=="__main__":
    unittest.main()
