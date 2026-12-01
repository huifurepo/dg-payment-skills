"""开通用户订阅：/kac-institutepay-ser/api/subscription/open

离线列举：python demo/subscription_open_demo.py --list
选择场景：python demo/subscription_open_demo.py --scenario card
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

# 其他选填：multi_period_name为名称；multi_period_no可自定义唯一合同号。
# bill_nos为分号分隔唯一账单号，数量须与已有模板相符，总长度不超过2000字符。
# custom_notify_url与后台推送分开；page_ret_url仅浏览器回跳，不证明业务成功。
# deduction_first_force仅Y启用绑卡即扣；需确认短信时序和0–6点限制，默认省略。
# 已加密*_rsa可放data，同名字段不要同时出现在sensitive里。

def scenario_card(example):
    """卡号绑卡。

    已取得用户授权和项目配置，使用卡号绑卡。先准备已有模板；返回授权链接后仍需用户完成页面授权。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-OPEN-CARD",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        'project_no': "DEMO-PROJECT",
        # 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        'template_id': "DEMO-TEMPLATE",
        # 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        'bind_card_method': "1",
        # 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        'card_name': "离线演示用户",
        # 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        'bank_id': "00000000",
        # 选填：D为借记卡；按实际卡类型选择C/D/S。
        'dc_type': "D",
        # 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        'page_ret_url': "https://example.invalid/return",
    })

    # 敏感明文独立提供，由客户端用平台公钥加密；不要写入日志。
    sensitive_data = example.sensitive({
        # 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        'cert_no_rsa': "SYNTHETIC-ID",
        # 必填敏感明文：手机号；不要同时在data中再传同名密文。
        'mobile_no_rsa': "SYNTHETIC-MOBILE",
        # 卡号绑卡时必填：银行卡明文，由客户端加密；一键绑卡场景不默认填此字段。
        'card_no_rsa': "SYNTHETIC-CARD",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "multi_period_no": "DEMO-CONTRACT",
        "user_no": "DEMO-USER",
        "agreement_url": "https://example.invalid/authorize?token=synthetic",
        "auth_token": "DEMO-AUTH-TOKEN"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.open_subscription(request_data, sensitive_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif isinstance(response.get('agreement_url'), str) and response['agreement_url']:
        example.message = "协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。"
    else:
        example.message = "授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。"
    return response


def scenario_one_click(example):
    """一键绑卡。

    银行需在项目支持列表内。选择一键绑卡，仍提供姓名、证件和手机号；不默认附加银行卡号。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-OPEN-ONE-CLICK",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        'project_no': "DEMO-PROJECT",
        # 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        'template_id': "DEMO-TEMPLATE",
        # 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        'bind_card_method': "2",
        # 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        'card_name': "离线演示用户",
        # 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        'bank_id': "00000000",
        # 选填：D为借记卡；按实际卡类型选择C/D/S。
        'dc_type': "D",
        # 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        'page_ret_url': "https://example.invalid/return",
    })

    # 敏感明文独立提供，由客户端用平台公钥加密；不要写入日志。
    sensitive_data = example.sensitive({
        # 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        'cert_no_rsa': "SYNTHETIC-ID",
        # 必填敏感明文：手机号；不要同时在data中再传同名密文。
        'mobile_no_rsa': "SYNTHETIC-MOBILE",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "multi_period_no": "DEMO-CONTRACT",
        "user_no": "DEMO-USER",
        "agreement_url": "https://example.invalid/authorize?token=synthetic",
        "auth_token": "DEMO-AUTH-TOKEN"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.open_subscription(request_data, sensitive_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif isinstance(response.get('agreement_url'), str) and response['agreement_url']:
        example.message = "协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。"
    else:
        example.message = "授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。"
    return response


def scenario_token(example):
    """有效token再次调用。

    同一用户前次返回的token仍在2小时有效期内。此次请求使用新的请求流水；不能把token当作任意用户的授权。
    """
    # 第1步：逐字段准备请求；live使用请求文件的完整data，不从离线值补字段。
    request_data = example.business({
        # 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id': "DEMO-OPEN-TOKEN",
        # 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date': "20261115",
        # 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        'project_no': "DEMO-PROJECT",
        # 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        'template_id': "DEMO-TEMPLATE",
        # 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        'bind_card_method': "2",
        # 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        'card_name': "离线演示用户",
        # 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        'bank_id': "00000000",
        # 选填：D为借记卡；按实际卡类型选择C/D/S。
        'dc_type': "D",
        # 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        'page_ret_url': "https://example.invalid/return",
        # 选填：同一用户再次调用时使用先前返回的token，文档有效期2小时；不可跨用户复用。
        'auth_token': "DEMO-AUTH-TOKEN",
    })

    # 敏感明文独立提供，由客户端用平台公钥加密；不要写入日志。
    sensitive_data = example.sensitive({
        # 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        'cert_no_rsa': "SYNTHETIC-ID",
        # 必填敏感明文：手机号；不要同时在data中再传同名密文。
        'mobile_no_rsa': "SYNTHETIC-MOBILE",
    })

    # 第2步：本场景明确的离线返回；live只使用真实平台响应。
    example.reply({
        "resp_code": "00000000",
        "multi_period_no": "DEMO-CONTRACT",
        "user_no": "DEMO-USER",
        "agreement_url": "https://example.invalid/authorize?token=synthetic",
        "auth_token": "DEMO-AUTH-TOKEN"
    })

    # 第3步：直接调用具名接口，返回前公共客户端已完成验签。
    response = example.client.open_subscription(request_data, sensitive_data)

    # 第4步：按实际状态处理，缺字段和类型变化进入待确认，不重新强校验返回。
    if response.get('resp_code') != '00000000':
        example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。"
    elif isinstance(response.get('agreement_url'), str) and response['agreement_url']:
        example.message = "协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。"
    else:
        example.message = "授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。"
    return response


SCENARIOS = {
    'card': (scenario_card, "卡号绑卡"),
    'one-click': (scenario_one_click, "一键绑卡"),
    'token': (scenario_token, "有效token再次调用"),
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
