import json
from pathlib import Path
import unittest
from util import crypto_util as crypto
from util.client_util import ConfigUtil, MockTransportUtil, SubscriptionClientUtil
from util.contract_util import validate
from util.decimal_number_util import DecimalNumberUtil
from fixture_util import FixtureUtil, sample


class DecimalResponseTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.demo=FixtureUtil()
        cls.fixture=json.loads((Path(__file__).resolve().parents[1]/'test_data/decimal_response_vectors_data.json').read_text())

    def call(self, raw, config=None):
        return SubscriptionClientUtil(config or self.demo.config,MockTransportUtil(lambda *_:raw)).query_bill(sample('bill-query','request'))

    def signed(self, data):
        return crypto.canonical({'data':data,'sign':crypto.sign(crypto.canonical(data),self.demo.platform)})

    def test_original_java_signed_vectors(self):
        for vector in self.fixture['cases']:
            with self.subTest(vector=vector['name']):
                canonical=crypto.canonical(crypto.decode_response(vector['input']))
                self.assertEqual(canonical,vector['canonical'])
                self.assertTrue(crypto.verify(canonical,vector['signature'],self.fixture['public_key']))
                self.assertFalse(crypto.verify(canonical+'x',vector['signature'],self.fixture['public_key']))

    def test_realistic_response_and_tamper(self):
        vector=self.fixture['cases'][0]
        raw='{"data":'+vector['input']+',"sign":'+json.dumps(vector['signature'])+'}'
        config=ConfigUtil('DEMO-SYSTEM',self.demo.merchant,self.fixture['public_key'])
        result=self.call(raw,config)
        self.assertEqual([crypto.canonical(result[k]) for k in ('bill_amt','charge_amt','wait_charge_amt')],['0.01','0.01','0.00'])
        for altered in [raw.replace('"bill_amt":0.01','"bill_amt":0.02'),raw.replace('"bill_amt":0.01','"bill_amt":0.001'),raw.replace('"wait_charge_amt":0.00','"wait_charge_amt":0.0'),raw.replace('"knock_off_amt":"0.00"','"knock_off_amt":"0.01"')]:
            with self.assertRaisesRegex(ValueError,'Response signature invalid'):self.call(altered,config)
        with self.assertRaisesRegex(ValueError,'Response signature invalid'):self.call(raw)

    def test_signed_response_types_are_preserved(self):
        data=sample('bill-query','response')|{'wait_charge_amt':'0.00','charge_amt':0}
        for value in ['0.00','1.0','1.2300','99999999999.99','0.001','-0.01','100000000000.00']:
            data['bill_amt']=DecimalNumberUtil(value)
            result=self.call(self.signed(data))
            self.assertEqual(result['bill_amt'].lexeme,value);self.assertEqual(result['charge_amt'],0)
        for partial in [{},{'contact_name':None,'req_date':'not-a-date','bill_no':123,'status':[],'bill_amt':True,'extra':['x']}]:
            result=self.call(self.signed(partial))
            self.assertEqual(crypto.canonical(result),crypto.canonical(partial))
            validate('bill-query','response',result)

    def test_strict_request_and_ambiguous_json(self):
        for raw in ['1e-2','-0','-0.00','NaN','Infinity','01.00','1.','{"x":0.01,"x":0.02}','1'*127+'.00','9223372036854775808']:
            with self.subTest(raw=raw),self.assertRaises(ValueError):crypto.decode_response(raw)
        with self.assertRaises(ValueError):crypto.decode('{"bill_amt":0.01}')
        with self.assertRaises(ValueError):crypto.canonical(0.01)
        with self.assertRaisesRegex(ValueError,'Expected string'):
            validate('refund','request',sample('refund','request')|{'refund_amt':DecimalNumberUtil('0.01')})

    def test_nested_values_are_preserved(self):
        data={'multi_period_total_amt':DecimalNumberUtil('1.20'),'multi_period_info_details':[{'bill_amt':DecimalNumberUtil('1.200'),'bill_no':123}],'knock_off_amt':DecimalNumberUtil('0.00')}
        self.assertEqual(crypto.canonical(self.call(self.signed(data))),crypto.canonical(data))
        with self.assertRaisesRegex(ValueError,'Unknown request field'):
            validate('subscription-open','request',sample('subscription-open','request')|{'alias_labels':'old'})
