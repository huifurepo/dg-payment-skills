import base64

import concurrent.futures

import hashlib

import http.client

import json

import os

from pathlib import Path

import ssl

import subprocess

import sys

import tempfile

import threading

import unittest

from unittest.mock import patch

from datetime import datetime, timedelta, timezone

from urllib.parse import urlencode

from cryptography import x509

from cryptography.hazmat.primitives import hashes, serialization

from cryptography.hazmat.primitives.asymmetric import padding

from cryptography.x509.oid import NameOID

from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from util import crypto_util as crypto

from util.client_util import ConfigUtil, DEFAULT_SOURCE, HttpUtil, MockTransportUtil, SOURCE_HEADER, HUIFU_ID_HEADER, SubscriptionClientUtil, source_value, wire_headers

from util.contract_util import CONTRACTS, METHODS, error_descriptions, validate

from fixture_util import FixtureUtil, sample

class ProtocolTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.demo = FixtureUtil()

    def test_all_nine_methods_and_default_headers(self):
        self.assertEqual(len(METHODS), 9)
        self.assertNotIn(15, [c['number'] for c in CONTRACTS.values()])
        self.demo.transport.requests.clear()
        for slug in METHODS:
            with self.subTest(slug=slug):
                self.assertEqual(self.demo.invoke(slug)['resp_code'], '00000000')
                path, body, headers = self.demo.transport.requests[-1]
                self.assertEqual(path, CONTRACTS[slug]['uri'])
                self.assertEqual(headers[SOURCE_HEADER], 'hfss/1.0.0')
                request = crypto.decode(body)
                self.assertEqual(headers[HUIFU_ID_HEADER], request['sys_id'])
                self.assertEqual(headers[HUIFU_ID_HEADER], 'DEMO-SYSTEM')
                self.assertNotIn(HUIFU_ID_HEADER, request)
                self.assertNotIn(HUIFU_ID_HEADER, request['data'])
                self.assertNotIn(SOURCE_HEADER, request)
                self.assertNotIn(SOURCE_HEADER, request['data'])
                self.assertIsInstance(request['data'], dict)
        self.assertEqual(len(self.demo.transport.requests), 9)

    def test_source_priority_and_invalid_values(self):
        with patch.dict(os.environ, {}, clear=True):
            self.assertEqual(source_value(), DEFAULT_SOURCE)
            os.environ['HUIFU_SKILL_SOURCE'] = 'ENV/2.0'
            self.assertEqual(source_value(), DEFAULT_SOURCE)
            self.assertEqual(source_value('Explicit/3 combo/1'), 'Explicit/3 combo/1')
            os.environ['HUIFU_SKILL_SOURCE'] = ''
            self.assertEqual(source_value(), DEFAULT_SOURCE)
            self.assertEqual(source_value('explicit'), 'explicit')
        for bad in ('', ' space', 'space ', '中', '\x7f', 'a\nb', 'a\rb'):
            with self.subTest(bad=repr(bad)), self.assertRaises(ValueError): source_value(bad)
        good = {'Content-Type':'application/json; charset=UTF-8', SOURCE_HEADER:DEFAULT_SOURCE, HUIFU_ID_HEADER:'DEMO-SYSTEM'}
        for headers in ({'Content-Type':good['Content-Type']}, good|{SOURCE_HEADER:None}, good|{'JPT-X-SKILL-SOURCE':'duplicate'}):
            with self.assertRaises(ValueError): wire_headers(headers, '{"sys_id":"DEMO-SYSTEM"}')

    def test_sys_id_copied_verbatim_without_changing_business_signature(self):
        demo = self.demo
        demo.invoke('subscription-query')
        before = crypto.decode(demo.transport.requests[-1][1])
        for sys_id in ('0', '00042-Ab_C', 'A'*32):
            client = SubscriptionClientUtil(ConfigUtil(sys_id, demo.merchant, demo.platform.public_key(), product_id='OTHER-PRODUCT', skill_source='custom/1'), demo.transport)
            client.query_subscription(sample('subscription-query','request'))
            _, body, headers = demo.transport.requests[-1]
            envelope = crypto.decode(body)
            self.assertEqual(headers[HUIFU_ID_HEADER], sys_id)
            self.assertEqual(envelope['sys_id'], sys_id)
            self.assertEqual(headers[SOURCE_HEADER], 'custom/1')
            self.assertEqual(envelope['data'], before['data'])
            self.assertEqual(envelope['sign'], before['sign'])
        for value in ('', 'A'*33, ' leading', 'trailing ', 'sys\r\nX: 1', 'sys\t', '系统', '\x7f', 123):
            with self.subTest(value=repr(value)), self.assertRaises(ValueError):
                ConfigUtil(value, demo.merchant, demo.platform.public_key())

    def test_sys_id_headers_rejected_before_transport_io(self):
        mock = MockTransportUtil(lambda *_: self.fail('Invalid request reached responder'))
        https = HttpUtil('https://127.0.0.1:1')
        good = {'Content-Type':'application/json; charset=UTF-8', SOURCE_HEADER:DEFAULT_SOURCE, HUIFU_ID_HEADER:'DEMO-SYSTEM'}
        bad = [{k:v for k,v in good.items() if k!=HUIFU_ID_HEADER}, good|{'JPT-X-SKILL-HUIFU_ID':'DEMO-SYSTEM'}]
        bad += [good|{HUIFU_ID_HEADER:v} for v in ('', None, 'OTHER', ' leading', 'sys\r\nX: 1', '系统', 'A'*33)]
        for headers in bad:
            for transport in (mock, https):
                with self.assertRaises(ValueError): transport.post(CONTRACTS['subscription-query']['uri'], '{"sys_id":"DEMO-SYSTEM"}', headers)
        for body in ('{}', '{"data":{"sys_id":"DEMO-SYSTEM"}}', '{"sys_id":0}', '{"sys_id":null}'):
            for transport in (mock, https):
                with self.assertRaises(ValueError): transport.post(CONTRACTS['subscription-query']['uri'], body, good)
        self.assertEqual(mock.requests, [])
        mixed = {'Content-Type':good['Content-Type'], 'JPT-X-SKILL-SOURCE':DEFAULT_SOURCE, 'JPT-X-SKILL-HUIFU_ID':'0'}
        self.assertEqual(wire_headers(mixed, '{"sys_id":"0"}'), mixed)

    def test_canonical_json_invariants(self):
        self.assertEqual(crypto.canonical(crypto.decode('{"😀":2,"\ue000":1,"n":null,"v":[null,{},[]]}')), '{"v":[null,{},[]],"😀":2,"\ue000":1}')
        self.assertEqual(crypto.canonical({'c':'\x0b\x7f\x85\u2028','literal':r'\u000b'}), r'{"c":"\u000B\u007F\u0085\u2028","literal":"\\u000b"}')
        for raw in ('{"a":1,"a":2}', '1.00', '1e1', '-0', '9223372036854775808', '-9223372036854775809', 'NaN', '{}\x00', '{}\v', '{"k":"\\ud800"}', '['*66+'0'+']'*66):
            with self.subTest(raw=raw[:40]), self.assertRaises((ValueError, RecursionError)): crypto.decode(raw)
        self.assertEqual(crypto.decode('9223372036854775807'), 9223372036854775807)
        self.assertEqual(crypto.canonical([True, False, 0]), '[true,false,0]')
        for value in (1.0, 2**63, {1:'number key'}):
            with self.assertRaises(ValueError): crypto.canonical(value)

    def test_original_java_fixed_vectors(self):
        vectors = json.loads((Path(__file__).resolve().parents[1]/'test_data/crypto_vectors_data.json').read_text(encoding='utf-8'))
        self.assertEqual(len(vectors), 5)
        for i, vector in enumerate(vectors):
            with self.subTest(vector=i):
                self.assertEqual(crypto.canonical(crypto.decode(vector['input'])).encode('utf-8'), vector['canonical'].encode('utf-8'))

    def test_rsa_pem_der_tamper_and_cipher_length(self):
        key = self.demo.merchant
        private = key.private_bytes(serialization.Encoding.DER, serialization.PrivateFormat.PKCS8, serialization.NoEncryption())
        public = key.public_key().public_bytes(serialization.Encoding.DER, serialization.PublicFormat.SubjectPublicKeyInfo)
        sig = crypto.sign('中文+/%', base64.b64encode(private))
        self.assertTrue(crypto.verify('中文+/%', sig, base64.b64encode(public)))
        self.assertFalse(crypto.verify('changed', sig, key.public_key()))
        self.assertFalse(crypto.verify('中文+/%', 'bad', key.public_key()))
        cipher = crypto.encrypt('synthetic 中文', key.public_key())
        self.assertEqual(key.decrypt(base64.b64decode(cipher), padding.PKCS1v15()).decode(), 'synthetic 中文')
        for value in ('', 'a'*65):
            with self.assertRaises(ValueError): crypto.encrypt(value, key.public_key())
        with self.assertRaises(ValueError): crypto.validate_ciphertext('plaintext', key.public_key())
        with self.assertRaises(ValueError): ConfigUtil('SYS', 'invalid', key.public_key())

    def test_document_fields_and_conditional_rules(self):
        for slug, contract in CONTRACTS.items():
            for direction in {f['direction'] for f in contract['fields']}:
                with self.subTest(slug=slug, direction=direction):
                    validate(slug, direction, sample(slug, direction))
        for field in ('req_seq_id','req_date','org_req_date'):
            data = sample('subscription-query','request')
            data[field] = 'x'*129 if field=='req_seq_id' else '20260230'
            with self.assertRaises(ValueError): validate('subscription-query','request',data)
        with self.assertRaises(ValueError):
            validate('subscription-open','request',sample('subscription-open','request')|{'req_seq_id':'x'*33})
        for amount in ('0.00','01.00','1.0','1.001','1e2',1.0):
            with self.subTest(amount=amount), self.assertRaises(ValueError):
                validate('refund','request', sample('refund','request')|{'refund_amt':amount})
        for status in (None, ''):
            validate('subscription-query','response',sample('subscription-query','response')|{'bind_status':status,'bind_card_mask':status})
        validate('bill-query','response',sample('bill-query','response')|{'wait_charge_amt':'0.00'})
        validate('notify-bind-card','push',sample('notify-bind-card','push')|{'multi_period_info_details':None})
        validate('subscription-query','response',{'resp_code':'22000004','resp_desc':'failure'})
        self.assertGreater(len(error_descriptions('22000004')),1)
        for bills in ('one;', 'one;one', '中'*2001):
            with self.assertRaises(ValueError): validate('subscription-open','request',sample('subscription-open','request')|{'bill_nos':bills})
        validate('subscription-open','request',sample('subscription-open','request')|{'bill_nos':'中'*2000})

    def test_sensitive_conflict_sms_receipt_and_unknown_fields(self):
        data = sample('subscription-open','request')
        with self.assertRaises(ValueError): self.demo.client.open_subscription(data, {'cert_no_rsa':'secret'})
        with self.assertRaises(ValueError): self.demo.client.record_sms(sample('sms-send-record','request'), '')
        data = {k:v for k,v in data.items() if not k.endswith('_rsa')}
        sensitive = {'cert_no_rsa':'SYNTHETIC', 'mobile_no_rsa':'SYNTHETIC'}
        before = len(self.demo.transport.requests)
        with self.assertRaises(TypeError): self.demo.client.open_subscription(data, sensitive, {})
        with self.assertRaises(ValueError): self.demo.client.open_subscription(data|{'undocumented_field':'{}'}, sensitive)
        self.assertEqual(len(self.demo.transport.requests), before)
        self.demo.client.open_subscription(data, sensitive)
        self.assertNotIn('SYNTHETIC', self.demo.transport.requests[-1][1])
        with self.assertRaises(ValueError): self.demo.client.open_subscription(data|{'bind_card_method':'1'}, sensitive)

    def test_response_signature_and_correlation(self):
        def mutate(field=None, value=None, resign=True):
            def respond(path, body):
                result = crypto.decode(self.demo.respond(path, body))
                if field: result['data'][field] = value
                if resign: result['sign'] = crypto.sign(crypto.canonical(result['data']), self.demo.platform)
                else: result['sign'] = 'bad'
                return crypto.canonical(result)
            return SubscriptionClientUtil(self.demo.config, MockTransportUtil(respond))
        request = sample('bill-query','request')
        with self.assertRaises(ValueError): mutate(resign=False).query_bill(request)
        for key,value in [('req_seq_id','OTHER'),('bill_no','OTHER'),('req_date','20260230')]:
            self.assertEqual(mutate(key,value).query_bill(request)[key],value)
        before = self.demo.client.query_bill(request)
        override = SubscriptionClientUtil(ConfigUtil('DEMO-SYSTEM', self.demo.merchant, self.demo.platform.public_key(), skill_source='custom/1'), self.demo.transport)
        self.assertEqual(before, override.query_bill(request))
        self.assertEqual(self.demo.transport.requests[-1][1], self.demo.transport.requests[-2][1])



class WireTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls): cls.demo = FixtureUtil()

    def test_real_https_all_methods_headers_tls_and_redirect(self):
        demo, seen = self.demo, []
        class Receiver(BaseHTTPRequestHandler):
            def log_message(self,*_): pass
            def do_POST(self):
                body = self.rfile.read(int(self.headers['Content-Length'])).decode('utf-8')
                seen.append((self.path, body, self.headers.get_all(SOURCE_HEADER), self.headers.get_all(HUIFU_ID_HEADER)))
                if self.headers.get(SOURCE_HEADER)=='redirect':
                    self.send_response(302); self.send_header('Location','/redirected'); self.end_headers(); return
                raw = demo.respond(self.path,body).encode()
                self.send_response(200); self.send_header('Content-Length',str(len(raw))); self.end_headers(); self.wfile.write(raw)
        with tempfile.TemporaryDirectory() as tmp:
            key = demo.platform
            name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME,'localhost')])
            now = datetime.now(timezone.utc)
            cert = (x509.CertificateBuilder().subject_name(name).issuer_name(name).public_key(key.public_key()).serial_number(x509.random_serial_number()).not_valid_before(now-timedelta(minutes=1)).not_valid_after(now+timedelta(days=1)).add_extension(x509.SubjectAlternativeName([x509.DNSName('localhost')]),False).sign(key,hashes.SHA256()))
            cert_file, key_file = Path(tmp)/'cert.pem',Path(tmp)/'key.pem'
            cert_file.write_bytes(cert.public_bytes(serialization.Encoding.PEM))
            key_file.write_bytes(key.private_bytes(serialization.Encoding.PEM,serialization.PrivateFormat.PKCS8,serialization.NoEncryption()))
            receiver = ThreadingHTTPServer(('127.0.0.1',0),Receiver)
            context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); context.load_cert_chain(cert_file,key_file)
            receiver.socket = context.wrap_socket(receiver.socket,server_side=True)
            thread = threading.Thread(target=receiver.serve_forever,daemon=True); thread.start()
            try:
                url = f'https://localhost:{receiver.server_port}'
                trust = ssl.create_default_context(cafile=str(cert_file))
                original = demo.client
                demo.client = SubscriptionClientUtil(demo.config,HttpUtil(url,context=trust))
                try:
                    for slug in METHODS: demo.invoke(slug)
                finally: demo.client = original
                self.assertEqual(len(seen),9)
                self.assertTrue(all(headers==['hfss/1.0.0'] for _,_,headers,_ in seen))
                for _, body, _, ids in seen:
                    self.assertEqual(ids, [crypto.decode(body)['sys_id']])
                    self.assertEqual(ids, ['DEMO-SYSTEM'])
                    self.assertNotIn(HUIFU_ID_HEADER, body)
                config = ConfigUtil('DEMO-SYSTEM',demo.merchant,demo.platform.public_key(),skill_source='Explicit/1')
                custom = SubscriptionClientUtil(config,HttpUtil(url,context=trust))
                custom.query_subscription(sample('subscription-query','request'))
                self.assertEqual(seen[-1][2],['Explicit/1'])
                self.assertEqual(seen[-1][1],seen[1][1])
                self.assertEqual(seen[-1][3], ['DEMO-SYSTEM'])
                changed_id = ConfigUtil('00042-Ab_C',demo.merchant,demo.platform.public_key())
                SubscriptionClientUtil(changed_id,HttpUtil(url,context=trust)).query_subscription(sample('subscription-query','request'))
                self.assertEqual(seen[-1][3], ['00042-Ab_C'])
                envelope = crypto.decode(seen[-1][1])
                self.assertEqual(envelope['sys_id'], '00042-Ab_C')
                self.assertEqual(envelope['data'], crypto.decode(seen[1][1])['data'])
                self.assertEqual(envelope['sign'], crypto.decode(seen[1][1])['sign'])
                with self.assertRaises(ssl.SSLCertVerificationError): SubscriptionClientUtil(config,HttpUtil(url)).query_subscription(sample('subscription-query','request'))
                with self.assertRaises(ValueError): HttpUtil(url,context=ssl._create_unverified_context())
                with self.assertRaises(ValueError): HttpUtil('http://localhost')
                config = ConfigUtil('DEMO-SYSTEM',demo.merchant,demo.platform.public_key(),skill_source='redirect')
                with self.assertRaises(RuntimeError): SubscriptionClientUtil(config,HttpUtil(url,context=trust)).query_subscription(sample('subscription-query','request'))
                self.assertEqual(len(seen),12)  # 9 defaults, source override, different sys_id, redirect; no retry/follow.
            finally:
                receiver.shutdown(); receiver.server_close(); thread.join()



if __name__=='__main__': unittest.main()
