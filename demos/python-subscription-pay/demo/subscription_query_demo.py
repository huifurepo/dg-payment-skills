"""用户订阅查询：/kac-institutepay-ser/api/subscription/query

离线列举：python demo/subscription_query_demo.py --list
选择场景：python demo/subscription_query_demo.py --scenario bound
真实调用：配置原包同名变量后，追加 --live 和 --request /私有目录/request.json。
文件含data及按需提供的sensitive/successful_receipt_id，全部真实值由调用方提供。
本文件明确写出合成请求；live完整替换它，场景名不能改变真实返回。
公共客户端统一校验请求、加双请求头、加密及签验；只阅读本文件即可理解业务步骤。
"""
import sys
from pathlib import Path

# 支持 python demo/本文件.py；从其他工作目录启动也能找到同级util与config。
if __package__ in (None, ''):
    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from util.demo_util import DemoUtil, options, failure

def scenario_bound(example):
    """已绑卡。

    按已保存的原开通流水查询，演示绑卡成功。绑卡成功仍不等于某一期付款成功。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-SUBQUERY-BOUND",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        'org_req_seq_id': "DEMO-OPEN-001",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "bind_status": "S",
        "multi_period_no": "DEMO-CONTRACT"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_subscription(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('bind_status') == "S":
        example.message = "已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。"
    elif response.get('bind_status') == "":
        example.message = "尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。"
    else:
        example.message = "绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。"
    return response


def scenario_unbound(example):
    """尚未绑卡。

    用户尚未完成授权，演示文档允许的空绑卡状态。缺失状态只提示待确认，不据此抛字段校验错误。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-SUBQUERY-UNBOUND",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        'org_req_seq_id': "DEMO-OPEN-001",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "bind_status": ""
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_subscription(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('bind_status') == "S":
        example.message = "已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。"
    elif response.get('bind_status') == "":
        example.message = "尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。"
    else:
        example.message = "绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。"
    return response


def scenario_after_timeout(example):
    """开通超时后查询。

    原开通请求超时但结果未知；本场景只查保存的原流水，不重新开通，也不替换原业务单。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-SUBQUERY-AFTER-TIMEOUT",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        'org_req_seq_id': "DEMO-OPEN-UNKNOWN",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "bind_status": "S",
        "multi_period_no": "DEMO-CONTRACT"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_subscription(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('bind_status') == "S":
        example.message = "已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。"
    elif response.get('bind_status') == "":
        example.message = "尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。"
    else:
        example.message = "绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。"
    return response


SCENARIOS = {
    'bound': (scenario_bound, "已绑卡"),
    'unbound': (scenario_unbound, "尚未绑卡"),
    'after-timeout': (scenario_after_timeout, "开通超时后查询"),
}


def main(arguments=None):
    selected = options(arguments, SCENARIOS)
    if selected.list:
        for name, (_, description) in SCENARIOS.items():
            print(name + '：' + description)
        return 0
    try:
        example = DemoUtil.from_options(selected)
        scenario, _ = SCENARIOS[selected.scenario]
        response = scenario(example)
        example.display(response)
        return 0
    except Exception as error:
        print(failure(error), file=sys.stderr)
        return 1


# 导入本模块不会发请求；只在命令行直接运行模块时执行选定场景。
if __name__ == '__main__':
    sys.exit(main())
