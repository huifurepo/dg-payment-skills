"""只提供公共配置、离线传输与展示；请求字段和业务分支留在接口文件。"""
import argparse
import re
from pathlib import Path
from cryptography.hazmat.primitives.asymmetric import rsa
from . import crypto_util as crypto
from .client_util import ConfigUtil, HttpUtil, MockTransportUtil, SubscriptionClientUtil


class DemoUtil:
    def __init__(self, actual_request=None, *, config=None, transport=None):
        self.live = config is not None
        self.message = ''
        self.response = None
        self.response_override = None
        self.invalid_signature = False
        self.actual_request = actual_request
        self.mock = None
        self.platform = None
        if self.live and actual_request is None:
            raise ValueError('Live requires explicit request data')
        if actual_request is not None:
            allowed = {'data', 'sensitive', 'successful_receipt_id'}
            if type(actual_request) is not dict or actual_request.keys() - allowed or type(actual_request.get('data')) is not dict:
                raise ValueError('Request file requires data and known keys')
            if 'sensitive' in actual_request and type(actual_request['sensitive']) is not dict:
                raise ValueError('Sensitive input requires an object')
            if 'successful_receipt_id' in actual_request and type(actual_request['successful_receipt_id']) is not str:
                raise ValueError('Receipt requires a string')
        if config is None:
            self.merchant = rsa.generate_private_key(public_exponent=65537, key_size=2048)
            self.platform = rsa.generate_private_key(public_exponent=65537, key_size=2048)
            config = ConfigUtil('DEMO-SYSTEM', self.merchant, self.platform.public_key())
            self.mock = MockTransportUtil(self._respond)
            transport = transport or self.mock
        self.config = config
        self.client = SubscriptionClientUtil(config, transport or HttpUtil(config.base_url()))

    def _respond(self, path, body):
        envelope = crypto.decode(body)
        if not crypto.verify(crypto.canonical(envelope['data']), envelope['sign'], self.merchant.public_key()):
            raise ValueError('Mock request signature invalid')
        data = self.response_override if self.response_override is not None else self.response
        if data is None:
            raise ValueError('Scenario must provide an explicit mock response')
        signature = crypto.sign(crypto.canonical(data), self.platform)
        if self.invalid_signature:
            signature = 'eA=='
        return crypto.canonical({'data': data, 'sign': signature})

    def business(self, offline_data):
        if self.actual_request is None:
            return offline_data
        data = self.actual_request['data'].copy()
        # 只允许原配置中的真实项目/模板作为默认值，不补离线样例字段。
        for field, value in (('project_no', self.config.projectNo), ('template_id', self.config.templateId)):
            if field in offline_data and field not in data and value:
                data[field] = value
        return data

    def sensitive(self, offline_data):
        return self.actual_request.get('sensitive', {}) if self.actual_request is not None else offline_data

    def receipt(self, offline_receipt):
        return self.actual_request.get('successful_receipt_id', '') if self.actual_request is not None else offline_receipt

    def reply(self, offline_response):
        # live客户端只读取真实平台响应，不使用这份模拟值。
        self.response = offline_response

    @staticmethod
    def redact(value):
        if isinstance(value, list):
            return [DemoUtil.redact(item) for item in value]
        if not isinstance(value, dict):
            return value
        visible = {
            'resp_code', 'status', 'trans_stat', 'bind_status', 'multi_period_status', 'bill_no',
            'multi_period_no', 'project_no', 'req_seq_id', 'req_date', 'refund_seq_id', 'bill_amt',
            'charge_amt', 'wait_charge_amt', 'knock_off_amt', 'refund_amt', 'multi_period_info_details',
            'bill_infos', 'bill_status', 'pay_status', 'pay_amt', 'ord_amt', 'msg_type',
        }
        return {
            key: DemoUtil.redact(item) if key in visible else '[已隐藏；原值保留在response变量中]'
            for key, item in value.items()
        }

    def display(self, response):
        print('模式：' + ('live' if self.live else 'mock（临时密钥，本地模拟）'))
        print('签验：已通过；仍需按业务状态判断结果')
        print('下一步：' + self.message)
        print('返回数据（脱敏展示，金额不经浮点转换）：')
        for name, value in self.redact(response).items():
            print('  ' + name + ': ' + crypto.canonical(value))

    @classmethod
    def from_options(cls, options):
        if not options.live:
            if options.request is not None:
                raise ValueError('Request file requires --live')
            return cls()
        if options.request is None:
            raise ValueError('Live requires --request readable.json')
        request = crypto.decode(options.request.read_text(encoding='utf-8'))
        return cls(request, config=ConfigUtil.from_env())


def options(arguments, scenarios):
    parser = argparse.ArgumentParser(description='默认离线模拟；一次选择一个场景。真实调用需--live及--request。')
    parser.add_argument('--live', action='store_true', help='显式开启真实请求，需原名配置及请求文件')
    parser.add_argument('--scenario', choices=scenarios, default=next(iter(scenarios)))
    parser.add_argument('--request', type=Path)
    parser.add_argument('--list', action='store_true', help='只列出场景，不读取密钥或发请求')
    return parser.parse_args(arguments)


def failure(error):
    # 仅输出已知字段名和固定建议，不把任意异常原文带到控制台。
    message = str(error)
    if message.startswith('Business processing incomplete'):
        return '业务处理未完成：本次不返回成功ACK，请检查接入的业务处理函数。'
    if message.startswith('Notification CLI is offline'):
        return '通知场景仅供离线演示；真实平台表单请交给 CommonAsynDemo 的业务适配函数。'
    field = re.fullmatch(r'(?:Missing |Expected string: |Length invalid: |Invalid calendar value: |Invalid decimal amount: )([a-z_]+)', message)
    if field:
        return '请求参数有误：检查字段 ' + field[1] + ' 的必填、字符串类型、长度及格式。'
    if 'signature' in message.lower():
        return '签验失败：检查平台公钥与网关环境，不处理为成功，也不跳过验签。'
    if isinstance(error, (ValueError, KeyError, OSError, TypeError)):
        return '配置、请求或连接有误：检查字段说明、--live、--request、原名密钥配置和host；真实调用不会补用演示参数。'
    return '网络或HTTP未得到可信结果：保留原单标识，按接口文件说明查询补偿，不自动重发资金请求。'
