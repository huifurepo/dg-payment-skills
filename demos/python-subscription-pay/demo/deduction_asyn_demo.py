"""自动代扣通知（AutomaticDeduction）：python -m demo.deduction_asyn_demo --list
pay_status=S成功、F失败。按原支付尝试流水关联，不能只按账单号永久去重；成功金额和原单核对后处理。
所有通知共用平台后台推送协议；本文件没有创建一个新的平台URL。
"""
import sys
from pathlib import Path

# 支持 python demo/本文件.py；从其他工作目录启动也能找到同级util与config。
if __package__ in (None, ''):
    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from cryptography.hazmat.primitives.asymmetric import rsa
from util import crypto_util as crypto
from util import asyn_notify_util
from util.demo_util import options, failure


def receive(resp_data, sign, public_key, business, projectNo='', huifuId=''):
    # 第1步：验平台原文签名；不要再次URL解码或重新JSON编码resp_data。
    def process(data):
        if data['msg_type'] != 'AutomaticDeduction':
            raise ValueError('Notification delivered to wrong handler')
        # 第2步：调用项目业务方法，核对身份/原单/金额并幂等处理后返回True。
        # 未接业务或失败时返回False/抛异常；验签成功不等于入账成功。
        return business(data) is True
    # 第3步：只有可靠处理成功才得到ACK，框架再返回HTTP200及该字符串。
    return asyn_notify_util.handle(resp_data, sign, public_key, process, projectNo, huifuId)


def run_scenario(scenario):
    if scenario not in ('success', 'business-failed', 'invalid-signature'):
        raise ValueError('Unknown scenario')
    # 下方仅模拟平台；真实通知不由商户签名，本文件不保存业务记录。
    private_key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
    notification = {'msg_type': 'AutomaticDeduction',
     'project_no': 'DEMO-PROJECT',
     'multi_period_no': 'DEMO-CONTRACT',
     'user_no': 'DEMO-USER',
     'bill_no': 'DEMO-BILL',
     'hf_seq_id': 'DEMO-PAYMENT',
     'pay_amt': '10.00',
     'pay_status': 'S'}
    raw = crypto.canonical(notification)
    sign = crypto.sign(raw, private_key)
    if scenario == 'invalid-signature':
        sign = 'eA=='
    # success模拟业务已处理；business-failed模拟业务失败，不能返回ACK。
    return receive(raw, sign, private_key.public_key(), lambda data: scenario != 'business-failed')


def main(arguments=None):
    selected = options(arguments, {'success': '业务成功', 'business-failed': '业务失败不ACK', 'invalid-signature': '验签失败不ACK'})
    if selected.list:
        print('success：业务成功\nbusiness-failed：业务失败不ACK\ninvalid-signature：验签失败不ACK')
        return 0
    try:
        if selected.live or selected.request is not None:
            raise ValueError('Notification CLI is offline; integrate receive into your callback')
        print(run_scenario(selected.scenario))
        print('这是离线应答演示；真实项目请向receive传入实际业务处理方法。')
        return 0
    except Exception as error:
        print(failure(error), file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
