"""多期账单查询：/kac-institutepay-ser/api/multiperiod/query

离线列举：python demo/multiperiod_query_demo.py --list
选择场景：python demo/multiperiod_query_demo.py --scenario details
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

def scenario_details(example):
    """读取各期账单。

    已取得合同号，读取账单明细；保存每期bill_no供短信日志、查账单及退款使用。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-MULTI-DETAILS",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        'multi_period_no': "DEMO-CONTRACT",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "multi_period_status": "PROCESS",
        "multi_period_info_details": [{
            "bill_no": "DEMO-BILL",
            "bill_amt": "10.00"
        }]
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_multiperiod(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif isinstance(response.get('multi_period_info_details'), list) and response['multi_period_info_details']:
        bill_numbers = []
        for detail in response['multi_period_info_details']:
            # 只读取可用项，其余原样保留，不做字段表强校验。
            if isinstance(detail, dict) and isinstance(detail.get('bill_no'), str):
                bill_numbers.append(detail['bill_no'])
        example.message = "已取得账单列表：逐项读取实际bill_no；缺字段的项保留待核对，不编造账单。"
        example.message += " 可读取的账单号数量：" + str(len(bill_numbers))
    else:
        example.message = "没有可用账单列表：等待出账通知或按原合同查询，不猜测账单号。"
    return response


def scenario_empty(example):
    """暂未取得明细。

    本地模拟尚无明细。不要根据模板或金额自行生成平台账单号；后续按合同查询或等待出账通知。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-MULTI-EMPTY",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        'multi_period_no': "DEMO-CONTRACT",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "multi_period_info_details": []
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_multiperiod(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif isinstance(response.get('multi_period_info_details'), list) and response['multi_period_info_details']:
        bill_numbers = []
        for detail in response['multi_period_info_details']:
            # 只读取可用项，其余原样保留，不做字段表强校验。
            if isinstance(detail, dict) and isinstance(detail.get('bill_no'), str):
                bill_numbers.append(detail['bill_no'])
        example.message = "已取得账单列表：逐项读取实际bill_no；缺字段的项保留待核对，不编造账单。"
        example.message += " 可读取的账单号数量：" + str(len(bill_numbers))
    else:
        example.message = "没有可用账单列表：等待出账通知或按原合同查询，不猜测账单号。"
    return response


SCENARIOS = {
    'details': (scenario_details, "读取各期账单"),
    'empty': (scenario_empty, "暂未取得明细"),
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
