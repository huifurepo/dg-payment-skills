"""账单查询：/kac-institutepay-ser/api/bill/query2

离线列举：python demo/bill_query_demo.py --list
选择场景：python demo/bill_query_demo.py --scenario waiting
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
from util.decimal_number_util import DecimalNumberUtil

def scenario_waiting(example):
    """待扣或部分扣款。

    账单尚未全额扣款。查看实际状态和金额，继续按账单查询，不把请求成功当作付款完成。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-BILL-WAITING",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no': "DEMO-BILL",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "bill_no": "DEMO-BILL",
        "status": "PORTION_CHARGE",
        "bill_amt": "10.00",
        "charge_amt": "2.00",
        "wait_charge_amt": "8.00"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_bill(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('status') == "WAIT_CHARGE":
        example.message = "账单待扣款：按原账单计划处理，后续查询或等待代扣通知。"
    elif response.get('status') == "PORTION_CHARGE":
        example.message = "账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。"
    elif response.get('status') == "ALREADY_CHARGE":
        example.message = "账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。"
    elif response.get('status') == "REFUND":
        example.message = "账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。"
    else:
        example.message = "账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。"
    return response


def scenario_paid(example):
    """已扣款及裸数字金额。

    模拟 bill_amt 和 charge_amt 返回裸数字 0.01，wait_charge_amt 返回字符串 "0.00"，按原始类型验签。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-BILL-PAID",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no': "DEMO-BILL",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "bill_no": "DEMO-BILL",
        "status": "ALREADY_CHARGE",
        "bill_amt": DecimalNumberUtil("0.01"),
        "charge_amt": DecimalNumberUtil("0.01"),
        "wait_charge_amt": "0.00",
        "knock_off_amt": "0.00"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_bill(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('status') == "WAIT_CHARGE":
        example.message = "账单待扣款：按原账单计划处理，后续查询或等待代扣通知。"
    elif response.get('status') == "PORTION_CHARGE":
        example.message = "账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。"
    elif response.get('status') == "ALREADY_CHARGE":
        example.message = "账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。"
    elif response.get('status') == "REFUND":
        example.message = "账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。"
    else:
        example.message = "账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。"
    return response


def scenario_refunded(example):
    """已退款。

    账单显示已退款时，仍用原退款流水查具体退款记录；退款不会自动关闭整个订阅。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-BILL-REFUNDED",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no': "DEMO-BILL",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "bill_no": "DEMO-BILL",
        "status": "REFUND",
        "bill_amt": "10.00"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_bill(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('status') == "WAIT_CHARGE":
        example.message = "账单待扣款：按原账单计划处理，后续查询或等待代扣通知。"
    elif response.get('status') == "PORTION_CHARGE":
        example.message = "账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。"
    elif response.get('status') == "ALREADY_CHARGE":
        example.message = "账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。"
    elif response.get('status') == "REFUND":
        example.message = "账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。"
    else:
        example.message = "账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。"
    return response


SCENARIOS = {
    'waiting': (scenario_waiting, "待扣或部分扣款"),
    'paid': (scenario_paid, "已扣款及裸数字金额"),
    'refunded': (scenario_refunded, "已退款"),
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
