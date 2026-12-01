import importlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
from cryptography.hazmat.primitives import serialization
from fixture_util import FixtureUtil
from util import crypto_util as crypto
from util.client_util import ConfigUtil
from util.demo_util import DemoUtil
from util.asyn_notify_util import handle

TEST_DATA = Path(__file__).resolve().parents[1] / 'test_data'
API_CASES = json.loads((TEST_DATA / 'scenario_data.json').read_text())['cases']
NOTIFICATIONS = json.loads((TEST_DATA / 'notification_data.json').read_text())


class DemoTests(unittest.TestCase):
    def test_all_23_explicit_api_scenarios_and_headers(self):
        self.assertEqual(23, len(API_CASES))
        for row in API_CASES:
            with self.subTest(row=row['id'] if 'id' in row else row['operation']):
                module = importlib.import_module('demo.' + row['file'].replace('-', '_') + '_demo')
                call = getattr(module, 'scenario_' + row['scenario'].replace('-', '_'))
                example = DemoUtil()
                response = call(example)
                self.assertEqual(1, len(example.mock.requests))
                path, body, headers = example.mock.requests[0]
                envelope = crypto.decode(body)
                self.assertEqual(envelope['sys_id'], headers['jpt-x-skill-huifu_id'])
                self.assertEqual('hfss/1.0.0', headers['jpt-x-skill-source'])
                for field, value in row['request_fields'].items():
                    self.assertEqual(value, envelope['data'][field])
                for field, value in row['response_fields'].items():
                    self.assertEqual(value, response[field])
                self.assertNotIn('SYNTHETIC-', body)
                for override in ({}, {'resp_code': '00000000', 'status': [], 'trans_stat': 9,
                                      'bind_status': {}, 'agreement_url': False, 'new_field': True}):
                    example.response_override = override
                    self.assertEqual(override, call(example))

    def test_original_seven_configuration_names_and_request_override(self):
        fixture = FixtureUtil()
        private = fixture.merchant.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8,
                                                  serialization.NoEncryption()).decode()
        public = fixture.platform.public_key().public_bytes(serialization.Encoding.PEM,
                                                  serialization.PublicFormat.SubjectPublicKeyInfo).decode()
        values = dict(PRI_KEY=private, SYS_PUB_KEY=public, appId='ORIGINAL-APP', projectNo='REAL-PROJECT',
                      templateId='REAL-TEMPLATE', huifuId='REAL-MERCHANT', host='localhost:9443')
        with patch.dict(os.environ, values, clear=True):
            config = ConfigUtil.from_env()
            from demo.common_asyn_demo import process_asyn_result
            raw='{ "msg_type":"BindCard", "project_no":"REAL-PROJECT", "literal":"+/%20中文" }'
            form={'resp_data':raw,'sign':crypto.sign(raw,fixture.platform)}
            self.assertTrue(process_asyn_result(form,lambda _:True).startswith('RECV_ORD_ID_'))
            for result in (False,1,None):
                with self.assertRaises(RuntimeError):
                    process_asyn_result(form,lambda _:result)
            for invalid in ({}, {'resp_data': [], 'sign':form['sign']}, {'resp_data':raw+' ', 'sign':form['sign']}):
                with self.assertRaises(ValueError):
                    process_asyn_result(invalid,lambda _:True)
        self.assertEqual(('ORIGINAL-APP','REAL-PROJECT','REAL-TEMPLATE','REAL-MERCHANT','https://localhost:9443'),
                         (config.appId,config.projectNo,config.templateId,config.huifuId,config.base_url()))
        example = DemoUtil({'data': {}}, config=config, transport=fixture.transport)
        self.assertEqual({'project_no':'REAL-PROJECT','template_id':'REAL-TEMPLATE'},
                         example.business({'project_no':'MOCK','template_id':'MOCK','card_name':'MOCK'}))
        example = DemoUtil({'data': {'project_no':'CALLER'}}, config=config, transport=fixture.transport)
        self.assertEqual({'project_no':'CALLER'},example.business({'project_no':'MOCK'}))
        with self.assertRaises(ValueError):
            DemoUtil({'data':{}, 'extensions':{}}, config=config, transport=fixture.transport)

    def test_notifications_only_ack_after_verified_business_processing(self):
        fixture = FixtureUtil()
        for row in NOTIFICATIONS:
            module = importlib.import_module('demo.'+row['module'])
            self.assertTrue(module.run_scenario('success').startswith('RECV_ORD_ID_'))
            for scenario in ('business-failed','invalid-signature'):
                with self.assertRaises((ValueError,RuntimeError)):
                    module.run_scenario(scenario)
            # 字段表之外的属性和裸小数保留；不强制类型、日期或金额转换。
            raw = '{ "literal":"+/%20%2B&中文", "amount":0.00, "msg_type":'+json.dumps(row['type'])+'}'
            sign = crypto.sign(raw, fixture.platform)
            received = []
            def business(data):
                received.append(data)
                return True
            ack = module.receive(raw, sign, fixture.platform.public_key(), business)
            self.assertTrue(ack.startswith('RECV_ORD_ID_'))
            self.assertEqual('0.00', crypto.canonical(received[0]['amount']))
            for bad_raw,bad_sign in [(raw+' ',sign),(raw,'eA==')]:
                with self.assertRaises(ValueError):
                    module.receive(bad_raw,bad_sign,fixture.platform.public_key(),business)
            self.assertEqual(1,len(received))
            with self.assertRaises(RuntimeError):
                module.receive(raw,sign,fixture.platform.public_key(),lambda _:False)
            with self.assertRaises(RuntimeError):
                module.receive(raw,sign,fixture.platform.public_key(),lambda _:(_ for _ in ()).throw(RuntimeError('fail')))
        raw=crypto.canonical({'msg_type':'BindCard','project_no':'OTHER'})
        with self.assertRaises(ValueError):
            handle(raw,crypto.sign(raw,fixture.platform),fixture.platform.public_key(),lambda _:True,'EXPECTED')

    def test_direct_commands_and_explicit_live_guard(self):
        env = {k:v for k,v in os.environ.items() if k not in ('PRI_KEY','SYS_PUB_KEY','appId','projectNo','templateId','huifuId','host')}
        cmd=[sys.executable,'-m','demo.bill_query_demo']
        for args in (['--list'],['--scenario','paid']):
            result=subprocess.run(cmd+args,env=env,capture_output=True,text=True)
            self.assertEqual(0,result.returncode,result.stderr)
        for args in (['--live'],['--request','missing.json'],['--scenario','missing']):
            result=subprocess.run(cmd+args,env=env,capture_output=True,text=True)
            self.assertNotEqual(0,result.returncode)
            self.assertNotIn('签验：已通过',result.stdout)
        with tempfile.TemporaryDirectory() as tmp:
            request=Path(tmp)/'request_data.json';request.write_text('{"data":{}}')
            result=subprocess.run(cmd+['--live','--request',str(request)],env=env,capture_output=True,text=True)
            self.assertNotEqual(0,result.returncode)
            self.assertNotIn('签验：已通过',result.stdout)
