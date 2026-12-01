"""退款查询：/kac-institutepay-ser/api/refund/query

离线列举：python demo/refund_query_demo.py --list
选择场景：python demo/refund_query_demo.py --scenario success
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

def scenario_success(example):
    """退款成功。

    使用原退款记录中的定位流水查询，只有实际业务状态S表示该笔退款成功。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-REFQUERY-SUCCESS",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        'refund_seq_id': "DEMO-REFUND",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "trans_stat": "S",
        "refund_amt": "2.00"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_refund(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('trans_stat') == "S":
        example.message = "该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。"
    elif response.get('trans_stat') == "P":
        example.message = "退款仍在处理中：保存原退款定位流水，使用query_refund查询；不重复申请。"
    elif response.get('trans_stat') == "F":
        example.message = "该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。"
    else:
        example.message = "退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。"
    return response


def scenario_pending(example):
    """退款处理中。

    仍在处理中时继续按原单查询或等待可信通知，不更换退款流水重新申请。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-REFQUERY-PENDING",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        'refund_seq_id': "DEMO-REFUND",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "trans_stat": "P"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_refund(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('trans_stat') == "S":
        example.message = "该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。"
    elif response.get('trans_stat') == "P":
        example.message = "退款仍在处理中：保存原退款定位流水，使用query_refund查询；不重复申请。"
    elif response.get('trans_stat') == "F":
        example.message = "该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。"
    else:
        example.message = "退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。"
    return response


def scenario_failed(example):
    """退款失败。

    查询接口本身成功，查询到的退款却失败；按原记录排查原因，不将resp_code成功映射为退款成功。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-REFQUERY-FAILED",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        'refund_seq_id': "DEMO-REFUND",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "trans_stat": "F"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.query_refund(request_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif response.get('trans_stat') == "S":
        example.message = "该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。"
    elif response.get('trans_stat') == "P":
        example.message = "退款仍在处理中：保存原退款定位流水，使用query_refund查询；不重复申请。"
    elif response.get('trans_stat') == "F":
        example.message = "该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。"
    else:
        example.message = "退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。"
    return response


SCENARIOS = {
    'success': (scenario_success, "退款成功"),
    'pending': (scenario_pending, "退款处理中"),
    'failed': (scenario_failed, "退款失败"),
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
