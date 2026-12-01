"""参考原包CommonAsynResultController：把框架已解析的表单交给process_asyn_result。"""
import os
import sys
from pathlib import Path

# 支持 python demo/本文件.py；从其他工作目录启动也能找到同级util与config。
if __package__ in (None, ''):
    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from util.asyn_notify_util import handle


def process_asyn_result(form, business):
    # 表单由框架解码一次；不可再次unquote。business收到已验签的通知对象。
    if not isinstance(form.get('resp_data'), str) or not isinstance(form.get('sign'), str):
        raise ValueError('Expected resp_data and sign form strings')
    return handle(form['resp_data'], form['sign'], os.environ.get('SYS_PUB_KEY', ''), business,
                  os.environ.get('projectNo', ''), os.environ.get('huifuId', ''))


# 控制器中调用process_asyn_result(form, your_business_handler)。
# 成功：HTTP200返回ACK；验签/业务失败：捕获异常，返回非200，不输出成功ACK。
# your_business_handler按msg_type分派；五个*_asyn_demo.py说明各类型的业务注意点。
# 不提供默认返回True的真实处理器，不把前端回跳或交易异步套用成后台推送。
if __name__ == '__main__':
    print('此模块供项目控制器调用；离线演示：python -m demo.bind_card_asyn_demo')
