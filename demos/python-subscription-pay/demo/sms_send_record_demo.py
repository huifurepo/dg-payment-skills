"""短信发送日志上送：/kac-institutepay-ser/api/contract/sms/send/record

离线列举：python demo/sms_send_record_demo.py --list
选择场景：python demo/sms_send_record_demo.py --scenario first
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

def scenario_first(example):
    """首次扣费通知记录。

    商户短信供应商已经确认发送成功，才上送首次扣费通知记录。本接口不会替商户发送短信。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-SMS-FIRST",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no': "DEMO-BILL",
        # 必填：实际短信发送成功时间；Demo按14位年月日时分秒处理，原文格式差异见README。
        'send_time': "20261115120000",
        # 必填：1首次扣费通知，2扣费预通知；选择与已发送短信一致的类型。
        'sms_notification_type': "1",
        # 必填：S表示短信已经发送成功；发送失败时不能用此接口假报成功。
        'status': "S",
        # 必填：实际发送的短信内容；包含商户名称及金额，具体文案按对接要求确认。
        'msg_body': "演示商户：扣费通知，金额10.00元（离线文案）",
    })

    # 敏感明文独立提供，由客户端用平台公钥加密；不要写入日志。
    sensitive_data = example.sensitive({
        # 必填敏感明文：短信实际接收号码；使用平台公钥加密，不发送明文。
        'user_mobile_rsa': "SYNTHETIC-MOBILE",
    })

    # 只用于本地审计，不进入data；live需实际发送成功的回执。
    receipt_id = example.receipt("MOCK-SENT-FIRST")

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.record_sms(request_data, receipt_id, sensitive_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    else:
        example.message = "短信日志已受理：保存本地发送回执和上送记录；真实短信由商户发送，日志不会触发扣款。"
    return response


def scenario_reminder(example):
    """扣费预通知记录。

    本期扣费预通知已经发送成功，保存真实发送回执再上送日志。日志不触发扣款，扣款遵循账单原计划。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-SMS-REMINDER",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no': "DEMO-BILL",
        # 必填：实际短信发送成功时间；Demo按14位年月日时分秒处理，原文格式差异见README。
        'send_time': "20261115120000",
        # 必填：1首次扣费通知，2扣费预通知；选择与已发送短信一致的类型。
        'sms_notification_type': "2",
        # 必填：S表示短信已经发送成功；发送失败时不能用此接口假报成功。
        'status': "S",
        # 必填：实际发送的短信内容；包含商户名称及金额，具体文案按对接要求确认。
        'msg_body': "演示商户：扣费预通知，金额10.00元（离线文案）",
    })

    # 敏感明文独立提供，由客户端用平台公钥加密；不要写入日志。
    sensitive_data = example.sensitive({
        # 必填敏感明文：短信实际接收号码；使用平台公钥加密，不发送明文。
        'user_mobile_rsa': "SYNTHETIC-MOBILE",
    })

    # 只用于本地审计，不进入data；live需实际发送成功的回执。
    receipt_id = example.receipt("MOCK-SENT-REMINDER")

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.record_sms(request_data, receipt_id, sensitive_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    else:
        example.message = "短信日志已受理：保存本地发送回执和上送记录；真实短信由商户发送，日志不会触发扣款。"
    return response


SCENARIOS = {
    'first': (scenario_first, "首次扣费通知记录"),
    'reminder': (scenario_reminder, "扣费预通知记录"),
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
