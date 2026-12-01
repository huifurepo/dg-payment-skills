"""Request validation from the locked Word contract; request amounts remain strings."""
import json
import re
from datetime import datetime
from pathlib import Path
from urllib.parse import urlsplit

PAYLOAD = json.loads((Path(__file__).resolve().parents[1] / 'api_data/api_contract_data.json').read_text(encoding='utf-8'))
CONTRACTS = PAYLOAD['contracts']
METHODS = {slug: re.sub(r'(?<!^)(?=[A-Z])', '_', c['method']).lower()
           for slug, c in CONTRACTS.items() if c['method']}


def error_descriptions(code):
    return [r['description'] for r in PAYLOAD['errors'] if r['code'] == code]


def _field(f, data, key, required):
    value = data.get(key)
    mandatory = f['required'] in ('必填', 'Y')
    if required and mandatory and (key not in data or value is None or value == ''):
        raise ValueError('Missing '+f['path'])
    if key not in data:
        return
    if not mandatory and '为空' in f['description'] and (value is None or value == '' and f['container'] != 'array'):
        return
    if f['container'] == 'array':
        if type(value) is not list:
            raise ValueError('Expected array: '+key)
        return
    if type(value) is not str:
        raise ValueError('Expected string: '+key)
    value.encode('utf-8')
    if f['length'] is not None and (len(value)>f['length'] or f['fixed'] and len(value)!=f['length']):
        raise ValueError('Length invalid: '+key)
    if 'yyyyMMdd' in f['description'] or key in ('req_date', 'org_req_date', 'send_time'):
        fmt = '%Y%m%d%H%M%S' if f['length'] == 14 or key == 'send_time' else '%Y%m%d'
        if not value.isascii() or not value.isdigit() or datetime.strptime(value, fmt).strftime(fmt) != value:
            raise ValueError('Invalid calendar value: '+key)
    if '保留2位小数' in f['description'] or f['raw_type'] == '大于0，保留2位小数':
        if not re.fullmatch(r'(?:0|[1-9][0-9]*)\.[0-9]{2}', value) or ('大于0' in f['description']+f['raw_type'] and value=='0.00'):
            raise ValueError('Invalid decimal amount: '+key)


def validate(slug, direction, data):
    if direction != 'request':
        return  # Only outbound request fields are schema-validated.
    if type(data) is not dict:
        raise ValueError('Business data must be an object')
    fields = [f for f in CONTRACTS[slug]['fields'] if f['direction'] == direction]
    if not fields:
        raise ValueError('Unknown contract direction')
    allowed = set()
    for f in fields:
        path = f['path']
        if '[].' in path:
            parent, child = path.split('[].', 1)
            if isinstance(data.get(parent), list):
                for item in data[parent]:
                    if type(item) is not dict:
                        raise ValueError('Array requires object elements')
                    _field(f, item, child, True)
        else:
            allowed.add(path)
            _field(f, data, path, True)
    if data.keys()-allowed:
        raise ValueError('Unknown request field')
    enums = {'bind_card_method': ('1','2'), 'deduction_first_force': ('Y',), 'dc_type': ('C','D','S'),
             'sms_notification_type': ('1','2')}
    for key, values in enums.items():
        if key in data and data[key] not in values:
            raise ValueError('Unsupported '+key)
    if data.get('bind_card_method')=='1' and not data.get('card_no_rsa'):
        raise ValueError('Card number required for method 1')
    if 'bill_nos' in data:
        parts = data['bill_nos'].split(';')
        if len(data['bill_nos'])>2000 or '' in parts or len(parts)!=len(set(parts)):
            raise ValueError('Invalid bill_nos')
    if slug=='sms-send-record' and data['status']!='S':
        raise ValueError('Only successful SMS receipts may be reported')
    for key in ('page_ret_url','custom_notify_url'):
        if key in data:
            u = urlsplit(data[key])
            if u.scheme not in ('http','https') or not u.hostname or any(c.isspace() for c in data[key]):
                raise ValueError('Invalid '+key)
