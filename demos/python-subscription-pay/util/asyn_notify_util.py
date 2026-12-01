"""只负责通知验签和应答时序；业务处理由调用方传入，不创建存储层。"""
import hashlib
from . import crypto_util as crypto


def handle(raw, sign, public_key, business, projectNo='', huifuId=''):
    # raw必须是框架表单解码一次得到的resp_data；不能再次URL解码或重新编码。
    if len(raw.encode('utf-8')) > 1048576 or not crypto.verify(raw, sign, public_key):
        raise ValueError('Notification signature invalid')
    data = crypto.decode_response(raw)
    if not isinstance(data, dict) or data.get('msg_type') not in (
            'BindCard', 'BillRelease', 'AutomaticDeduction', 'InPreRefund', 'IcsAutoRefund'):
        raise ValueError('Unknown notification type')
    if (projectNo and 'project_no' in data and data['project_no'] != projectNo
            or huifuId and 'huifu_id' in data and data['huifu_id'] != huifuId):
        raise ValueError('Notification identity mismatch')
    # 不按字段表校验返回。调用方负责原单、身份、金额与幂等，可靠处理后才返回True。
    if business(data) is not True:
        raise RuntimeError('Business processing incomplete; do not ACK')
    # 稳定ACK不是去重实现；重复通知仍须由调用方的业务方法幂等处理。
    return 'RECV_ORD_ID_' + hashlib.sha256(raw.encode('utf-8')).hexdigest()
