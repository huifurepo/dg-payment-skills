"""仅供维护回归测试的合成夹具；不随Demo交付。"""
from cryptography.hazmat.primitives.asymmetric import rsa
from util import crypto_util as crypto
from util.client_util import ConfigUtil, MockTransportUtil, SubscriptionClientUtil
from util.contract_util import CONTRACTS, METHODS


def sample(slug, direction):
    values = dict(req_seq_id='DEMO0001', req_date='20261108', org_req_seq_id='DEMO-ORIGINAL',
        refund_seq_id='DEMO-REFUND', project_no='DEMO-PROJECT', user_no='DEMO-USER',
        multi_period_no='DEMO-CONTRACT', bill_no='DEMO-BILL', template_id='DEMO-TEMPLATE',
        resp_code='00000000', bind_status='Y' if slug=='multiperiod-query' else 'S',
        trans_stat='S', status='S' if slug=='sms-send-record' else 'WAIT_CHARGE', pay_status='S',
        msg_type=CONTRACTS[slug]['msg_type'], card_name='离线演示', bank_id='00000000', sms_notification_type='2',
        size='00000001', multi_period_status='PROCESS',
        hf_req_id='DEMO-ICS-REFUND', org_hf_req_id='DEMO-PAYMENT', ticket_id='DEMO-TICKET', msg_body='离线扣费预通知 1.00元')
    data = {}
    for f in CONTRACTS[slug]['fields']:
        if f['direction']!=direction or '[].' in f['path'] or f['required'] not in ('必填','Y'):
            continue
        name = f['name']
        if f['container']=='array':
            data[name] = []
        elif name in values:
            data[name] = values[name]
        elif 'amt' in name:
            data[name] = '1.00'
        elif 'yyyyMMdd' in f['description'] or name=='send_time':
            data[name] = '20261108120000' if f['length']==14 else '20261108'
        else:
            data[name] = '1'*f['length'] if f['fixed'] else 'DEMO'
    return data


class FixtureUtil:
    def __init__(self, skill_source=None):
        self.merchant = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        self.platform = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        self.transport = MockTransportUtil(self.respond)
        self.config = ConfigUtil('DEMO-SYSTEM', self.merchant, self.platform.public_key(), skill_source=skill_source)
        self.client = SubscriptionClientUtil(self.config, self.transport)

    def respond(self, path, body):
        request = crypto.decode(body)
        if not crypto.verify(crypto.canonical(request['data']), request['sign'], self.merchant.public_key()):
            raise ValueError('Mock rejected request signature')
        slug = next(s for s,c in CONTRACTS.items() if c['uri']==path)
        response = sample(slug, 'response')
        for key in ('req_date','req_seq_id','project_no','multi_period_no','bill_no','template_id','refund_amt'):
            if key in response and key in request['data']:
                response[key] = request['data'][key]
        return crypto.canonical({'data':response, 'sign':crypto.sign(crypto.canonical(response), self.platform)})

    def invoke(self, slug):
        data, sensitive = sample(slug, 'request'), {}
        for name in ('cert_no_rsa','mobile_no_rsa','card_no_rsa','user_mobile_rsa'):
            if name in data:
                del data[name]
                sensitive[name] = 'SYNTHETIC-NOT-CUSTOMER'
        method = getattr(self.client, METHODS[slug])
        if slug=='subscription-open':
            return method(data, sensitive)
        if slug=='sms-send-record':
            return method(data, 'MOCK-SENT-RECEIPT', sensitive)
        return method(data)
