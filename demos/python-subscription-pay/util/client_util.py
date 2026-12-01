"""Nine outbound operations, shared signing and mandatory tracking headers."""
import http.client
import json
import os
import re
import ssl
from dataclasses import dataclass
from pathlib import Path
from typing import Protocol
from urllib.parse import urlsplit
from . import crypto_util as crypto
from .contract_util import CONTRACTS, validate

SOURCE_HEADER = 'jpt-x-skill-source'
HUIFU_ID_HEADER = 'jpt-x-skill-huifu_id'
VERSION = json.loads((Path(__file__).resolve().parents[1] / 'api_data/version_data.json').read_text(encoding='utf-8'))
DEFAULT_SOURCE = VERSION['source_prefix']+'/'+VERSION['version']


def source_value(value=None):
    value = value if value is not None else DEFAULT_SOURCE
    if not isinstance(value, str) or not re.fullmatch('[\x20-\x7e]+', value) or value != value.strip():
        raise ValueError('Invalid source header')
    return value


def validate_sys_id(value):
    if not isinstance(value, str) or not re.fullmatch('[\x20-\x7e]{1,32}', value) or value != value.strip():
        raise ValueError('sys_id must be 1-32 printable ASCII bytes without surrounding whitespace')


def wire_headers(headers, body):
    lowered = {}
    for name, value in headers.items():
        if not isinstance(name, str) or not re.fullmatch('[A-Za-z0-9_-]+', name) or name.lower() in lowered:
            raise ValueError('Invalid or duplicate header')
        if not isinstance(value, str):
            raise ValueError('Header value must be a string')
        lowered[name.lower()] = source_value(value)
    if lowered.get('content-type') != 'application/json; charset=UTF-8' or SOURCE_HEADER not in lowered or HUIFU_ID_HEADER not in lowered:
        raise ValueError('Required JSON/source/huifu_id header missing')
    validate_sys_id(lowered[HUIFU_ID_HEADER])
    envelope = crypto.decode(body)
    if type(envelope) is not dict or lowered[HUIFU_ID_HEADER] != envelope.get('sys_id'):
        raise ValueError('Skill huifu_id header must equal envelope sys_id')
    return headers.copy()


@dataclass(frozen=True)
class ConfigUtil:
    # 沿用原Java配置名，appId写入外层sys_id；密钥接受PEM或Base64 DER。
    appId: str
    PRI_KEY: object
    SYS_PUB_KEY: object
    product_id: str | None = None
    skill_source: str | None = None
    projectNo: str = ''
    templateId: str = ''
    huifuId: str = ''
    host: str = 'kac.cloudpnr.com'

    def __post_init__(self):
        validate_sys_id(self.appId)
        if self.product_id is not None and (not isinstance(self.product_id, str) or not 1 <= len(self.product_id.encode('utf-8')) <= 32):
            raise ValueError('Invalid product ID')
        object.__setattr__(self, 'skill_source', source_value(self.skill_source))
        object.__setattr__(self, 'PRI_KEY', crypto.private_key(self.PRI_KEY))
        object.__setattr__(self, 'SYS_PUB_KEY', crypto.public_key(self.SYS_PUB_KEY))

    @classmethod
    def from_env(cls):
        # 由--live入口调用；不自动加载.env文件，不读取其他自定义环境变量。
        return cls(os.environ.get('appId', ''), os.environ.get('PRI_KEY', ''), os.environ.get('SYS_PUB_KEY', ''),
                   projectNo=os.environ.get('projectNo', ''), templateId=os.environ.get('templateId', ''),
                   huifuId=os.environ.get('huifuId', ''), host=os.environ.get('host') or 'kac.cloudpnr.com')

    def base_url(self):
        if not re.fullmatch(r'[a-zA-Z0-9.-]+(?::[0-9]+)?', self.host):
            raise ValueError('host must be a hostname, optionally with port')
        return 'https://' + self.host


class TransportUtil(Protocol):
    def post(self, path: str, body: str, headers: dict) -> str: ...


class HttpUtil:
    def __init__(self, base_url, *, context=None):
        url = urlsplit(base_url)
        if url.scheme!='https' or not url.hostname or url.username is not None or url.password is not None or url.query or url.fragment or url.path not in ('','/'):
            raise ValueError('Explicit HTTPS origin required')
        self.host, self.port = url.hostname, url.port
        self.context = context or ssl.create_default_context()
        self._validate_context()

    def _validate_context(self):
        if self.context.verify_mode != ssl.CERT_REQUIRED or not self.context.check_hostname:
            raise ValueError('TLS certificate and hostname verification required')

    def post(self, path, body, headers):
        if not re.fullmatch('/kac-institutepay-ser/api/[a-zA-Z0-9/]+', path):
            raise ValueError('Invalid API path')
        headers = wire_headers(headers, body)
        self._validate_context()
        connection = http.client.HTTPSConnection(self.host, self.port, context=self.context, timeout=5)
        try:
            connection.connect()
            connection.sock.settimeout(20)
            connection.request('POST', path, body.encode('utf-8'), headers)
            response = connection.getresponse()
            if response.status != 200:
                raise RuntimeError('Non-200 HTTP response; query original request before retrying')
            raw = response.read(1048577)
            if len(raw)>1048576:
                raise ValueError('Response too large')
            return raw.decode('utf-8')
        finally:
            connection.close()  # No redirects or automatic retries.


class MockTransportUtil:
    def __init__(self, responder):
        self.responder, self.requests = responder, []

    def post(self, path, body, headers):
        wire_headers(headers, body)
        self.requests.append((path, body, headers.copy()))
        return self.responder(path, body)


class SubscriptionClientUtil:
    def __init__(self, config: ConfigUtil, transport: TransportUtil):
        self.config, self.transport = config, transport

    def open_subscription(self, data, sensitive=None):
        return self._send('subscription-open', data, sensitive)

    def query_subscription(self, data): return self._send('subscription-query', data)
    def query_multiperiod(self, data): return self._send('multiperiod-query', data)
    def query_bill(self, data): return self._send('bill-query', data)
    def stop_subscription(self, data): return self._send('subscription-stop', data)
    def stop_bill(self, data): return self._send('bill-stop', data)
    def refund(self, data): return self._send('refund', data)
    def query_refund(self, data): return self._send('refund-query', data)

    def record_sms(self, data, successful_receipt_id, sensitive=None):
        if not isinstance(successful_receipt_id, str) or not successful_receipt_id.strip():
            raise ValueError('Actual successful SMS receipt required')
        return self._send('sms-send-record', data, sensitive)

    def _send(self, slug, data, sensitive=None):
        if type(data) is not dict:
            raise ValueError('Data object required')
        data = data.copy()
        rsa_fields = {'cert_no_rsa','mobile_no_rsa','card_no_rsa'} if slug=='subscription-open' else {'user_mobile_rsa'} if slug=='sms-send-record' else set()
        for name, plain in (sensitive or {}).items():
            if name not in rsa_fields or name in data:
                raise ValueError('Invalid/conflicting sensitive field')
            data[name] = crypto.encrypt(plain, self.config.SYS_PUB_KEY)
        for name in rsa_fields & data.keys():
            crypto.validate_ciphertext(data[name], self.config.SYS_PUB_KEY)
        validate(slug, 'request', data)
        envelope = {'sys_id':self.config.appId, 'data':data, 'sign':crypto.sign(crypto.canonical(data), self.config.PRI_KEY)}
        if len(envelope['sign'])>512:
            raise ValueError('Signature exceeds documented limit')
        if self.config.product_id is not None:
            envelope['product_id'] = self.config.product_id
        raw = self.transport.post(CONTRACTS[slug]['uri'], crypto.canonical(envelope),
                                  {'Content-Type':'application/json; charset=UTF-8', SOURCE_HEADER:self.config.skill_source,
                                   HUIFU_ID_HEADER:envelope['sys_id']})
        response = crypto.decode_response(raw)
        if type(response) is not dict or type(response.get('data')) is not dict or not isinstance(response.get('sign'), str):
            raise ValueError('Response envelope invalid')
        if not crypto.verify(crypto.canonical(response['data']), response['sign'], self.config.SYS_PUB_KEY):
            raise ValueError('Response signature invalid: SHA256WithRSA over canonical data; check platform public key/environment and unmodified response. Response is untrusted.')
        result = response['data']
        return result
