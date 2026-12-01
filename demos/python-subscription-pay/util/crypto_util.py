"""KAC/Fastjson compatible JSON bytes and RSA; never fall back to plaintext."""
import base64
import json
from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import padding, rsa
from .decimal_number_util import DecimalNumberUtil


def canonical(value, depth=0):
    if depth > 64:
        raise ValueError('JSON nesting limit')
    if type(value) is dict:
        if any(type(k) is not str for k in value):
            raise ValueError('Object keys must be strings')
        keys = sorted(value, key=lambda k: k.encode('utf-16-be'))
        return '{' + ','.join(canonical(k, depth+1)+':'+canonical(value[k], depth+1)
                              for k in keys if value[k] is not None) + '}'
    if type(value) is list:
        return '[' + ','.join(canonical(v, depth+1) for v in value) + ']'
    if type(value) is str:
        value.encode('utf-8')  # Reject unpaired surrogates, including in object keys.
        escapes = {'"': '\\"', '\\': '\\\\', '\b': '\\b', '\f': '\\f', '\n': '\\n', '\r': '\\r', '\t': '\\t'}
        return '"' + ''.join(escapes.get(c) or (f'\\u{ord(c):04X}' if ord(c)<32 or 127<=ord(c)<=159 or c in '\u2028\u2029' else c) for c in value) + '"'
    if value is None:
        return 'null'
    if type(value) is bool:
        return 'true' if value else 'false'
    if type(value) is int and -(2**63) <= value < 2**63:
        return str(value)
    if type(value) is DecimalNumberUtil:
        return value.canonical()
    raise ValueError('Only exact signed 64-bit integers and JSON types supported')


def decode(raw):
    return _decode(raw, False)


def decode_response(raw):
    """Synchronous responses may contain exact decimal tokens."""
    return _decode(raw, True)


def _decode(raw, response):
    if not isinstance(raw, str):
        raise ValueError('UTF-8 decoded JSON string required')
    def integer(s):
        n = int(s)
        if s == '-0' or not -(2**63) <= n < 2**63:
            raise ValueError('Unsupported integer')
        return n

    def reject(_):
        raise ValueError('Floating/exponent/nonfinite values unsupported; use documented String')

    def pairs(items):
        result = {}
        for k, v in items:
            if k in result:
                raise ValueError('Duplicate JSON key')
            result[k] = v
        return result

    value = json.loads(raw, parse_int=integer, parse_float=DecimalNumberUtil if response else reject,
                       parse_constant=reject, object_pairs_hook=pairs)
    canonical(value)  # Depth/type/UTF-8 validation, without modifying parsed data.
    return value


def private_key(value):
    if isinstance(value, rsa.RSAPrivateKey):
        return value
    raw = value.encode() if isinstance(value, str) else value
    key = (serialization.load_pem_private_key(raw, password=None) if b'-----BEGIN' in raw
           else serialization.load_der_private_key(base64.b64decode(raw, validate=True), password=None))
    if not isinstance(key, rsa.RSAPrivateKey):
        raise ValueError('RSA private key required')
    return key


def public_key(value):
    if isinstance(value, rsa.RSAPublicKey):
        return value
    raw = value.encode() if isinstance(value, str) else value
    key = (serialization.load_pem_public_key(raw) if b'-----BEGIN' in raw
           else serialization.load_der_public_key(base64.b64decode(raw, validate=True)))
    if not isinstance(key, rsa.RSAPublicKey):
        raise ValueError('RSA public key required')
    return key


def sign(raw, key):
    return base64.b64encode(private_key(key).sign(raw.encode('utf-8'), padding.PKCS1v15(), hashes.SHA256())).decode('ascii')


def verify(raw, signature, key):
    try:
        public_key(key).verify(base64.b64decode(signature, validate=True), raw.encode('utf-8'), padding.PKCS1v15(), hashes.SHA256())
        return True
    except (InvalidSignature, ValueError, TypeError):
        return False


def encrypt(plain, key):
    key = public_key(key)
    if not isinstance(plain, str) or not plain or len(plain)>64 or len(plain.encode('utf-8'))>(key.key_size+7)//8-11:
        raise ValueError('Sensitive plaintext length invalid')
    return base64.b64encode(key.encrypt(plain.encode('utf-8'), padding.PKCS1v15())).decode('ascii')


def validate_ciphertext(value, key):
    if not isinstance(value, str) or len(base64.b64decode(value, validate=True)) != (public_key(key).key_size+7)//8:
        raise ValueError('Invalid RSA ciphertext length')
