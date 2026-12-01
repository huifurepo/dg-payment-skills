"""关闭订阅：/kac-institutepay-ser/api/multiperiod/stop

离线列举：python demo/subscription_stop_demo.py --list
选择场景：python demo/subscription_stop_demo.py --scenario stop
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

def scenario_stop(example):
    """主动解约。

    用户明确要求关闭合同，使用原合同号。请求受理后可查询合同状态；已付账单需要退款时另走退款接口。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-STOPSUB-STOP",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        'multi_period_no': "DEMO-CONTRACT",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "multi_period_no": "DEMO-CONTRACT"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.stop_subscription(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    else:
        example.message = "关闭请求已受理：使用query_multiperiod查原合同确认状态；不要自动退款或重发。"
    return response


def scenario_after_timeout(example):
    """停止请求超时后查询。

    前次关闭请求结果未知，此处仅查询原合同状态，不重复发送停止请求。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-STOPSUB-AFTER-TIMEOUT",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        'multi_period_no': "DEMO-CONTRACT",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "multi_period_status": "STOP"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_multiperiod(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('multi_period_status') == "STOP":
        example.message = "原合同已显示STOP：按实际合同状态处理后续业务；已支付账单仍单独处理退款。"
    else:
        example.message = "尚未确认合同已停止：保存实际返回，继续按原合同查询；不自动重发关闭请求。"
    return response


SCENARIOS = {
    'stop': (scenario_stop, "主动解约"),
    'after-timeout': (scenario_after_timeout, "停止请求超时后查询"),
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
