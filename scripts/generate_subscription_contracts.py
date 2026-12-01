#!/usr/bin/env python3
"""Generate KAC field contracts and reference tables from the locked Word XML."""
import argparse
import json
import re
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / json.loads((ROOT/'maintainer-contracts/subscription-source-lock.json').read_text())['document_xml']
W = '{http://schemas.openxmlformats.org/wordprocessingml/2006/main}'
METHODS = {
    1: ('subscription-open', 'openSubscription'), 2: ('subscription-query', 'querySubscription'),
    3: ('multiperiod-query', 'queryMultiperiod'), 4: ('bill-query', 'queryBill'),
    5: ('subscription-stop', 'stopSubscription'), 6: ('bill-stop', 'stopBill'),
    9: ('refund', 'refund'), 10: ('refund-query', 'queryRefund'),
    11: ('notify-bind-card', None), 12: ('notify-deduction', None),
    13: ('notify-bill-release', None), 14: ('notify-refund', None),
    16: ('sms-send-record', 'recordSms'),
    18: ('notify-ics-refund', None),
}


def cell_text(cell):
    return '\n'.join(''.join(t.text or '' for t in p.iter(W+'t')) for p in cell.findall(W+'p')).strip()


def contracts():
    body = ET.parse(SOURCE).getroot().find(W+'body')
    sections = json.loads((ROOT/'maintainer-contracts/subscription-document-layout.json').read_text())['document_sections']
    bill_query = json.loads((ROOT/'maintainer-contracts/subscription-refresh.json').read_text())['bill_query_update']
    result = {}
    for sec in sections:
        number = sec['number']
        if number not in METHODS:
            continue
        slug, method = METHODS[number]
        fields, direction, parent = [], None, ''
        for rowno, row in enumerate(body[sec['table']].findall(W+'tr')):
            cells = [cell_text(c) for c in row.findall(W+'tc')]
            text = cells[0] if cells else ''
            if '输入参数' in text:
                direction, parent = 'request', ''
            elif '异步输出' in text:
                direction, parent = 'async', ''
            elif '输出参数resp_data' in text:
                direction, parent = 'push', ''
            elif '输出参数' in text:
                direction, parent = 'response', ''
            if len(cells) != 5 or not re.fullmatch('[a-z][a-z0-9_]*', cells[1]):
                continue
            label, name, raw_type, required, description = cells
            if slug == 'bill-query' and direction == 'response' and name == 'wait_charge_amt':
                raw_type = bill_query['wait_charge_amt_type']
                description = bill_query['wait_charge_amt_description']
            size = re.search(r'(变长|定长)(\d+)位', raw_type)
            field = dict(direction=direction, path=parent+name, name=name, label=label,
                         raw_type=raw_type, required=required, description=description,
                         length=int(size[2]) if size else None,
                         fixed=bool(size and size[1]=='定长'),
                         container='array' if raw_type.startswith('List<') else None,
                         anchor=f"T{sec['table']}/R{rowno}", raw_cells=cells)
            fields.append(field)
            if field['container']:
                parent = name+'[].'
        notes=[]
        for index in range(sec['paragraph']+1,sec['table']):
            paragraph=body[index]
            text=''.join(t.text or '' for t in paragraph.iter(W+'t')).strip()
            if text and not re.match(r'^\(?https?://',text):
                notes.append(dict(anchor=f'P{index}',text=text))
        uri = bill_query['uri'] if slug == 'bill-query' else sec['uri']
        result[slug] = dict(number=number, title=sec['title'], method=method, uri=uri, notes=notes,
                            msg_type=sec['msg_type'], fields=fields,
                            transport_evidence='java' if number in (1,2,3,4,5,9,10) else 'same-product-inference' if method else 'java-generic-controller')
    return result


def products(data):
    def esc(x):
        return str(x if x is not None else '未知').replace('|', '\\|').replace('\n', '<br>')
    overview = ['# 订阅支付完整字段目录', '', '由锁定Word表格生成。所有路径相对业务data/resp_data；[]表示数组元素。空白必填栏为未知。公共信封见protocol-and-crypto。', '', '## 目录', '']
    overview += [f'- [{item["number"]} {item["title"]}](#{slug})' for slug,item in data.items()]
    body=ET.parse(SOURCE).getroot().find(W+'body')
    common=[]
    overview += ['', '## 公共信封', '', '| 方向 | 参数 | 中文名 | 定义 | 长度 | 必填 | 来源 |', '| --- | --- | --- | --- | --- | --- | --- |']
    for table,direction in [(15,'request'),(18,'response')]:
        for rowno,row in enumerate(body[table].findall(W+'tr')[1:],1):
            cells=[cell_text(c) for c in row.findall(W+'tc')]
            common.append(dict(direction=direction,raw_cells=cells,anchor=f'T{table}/R{rowno}'))
            overview.append('| '+' | '.join(esc(x) for x in [direction,*cells,f'T{table}/R{rowno}'])+' |')
    outputs = {}
    for slug, item in data.items():
        type_heading = '现行类型/长度' if slug == 'bill-query' else '原类型/长度'
        lines = [f'# {item["title"]}', '', f'正文编号：{item["number"]}。来源：副本-订阅支付API(9.15)，2026-11-15上传版。', '',
                 f'路径：`{item["uri"]}`。' if item['uri'] else f'推送类型：`{item["msg_type"]}`。', '',
                 f'Java/PHP方法：`{item["method"]}`；Python使用对应snake_case方法（见语言接入）。传输证据：{item["transport_evidence"]}。' if item['method'] else '后台推送与custom_notify_url交易异步分开配置。', '',
                 '代码任务联读 [协议](protocol-and-crypto.md)、[语言接入](language-support.md)；状态与条件联读 [差异](known-differences.md)、[状态及幂等](state-and-idempotency.md)。', '',
                 '## 字段', '', f'| 方向 | 路径 | 中文名 | {type_heading} | 必填原文 | 说明 | 来源 |', '| --- | --- | --- | --- | --- | --- | --- |']
        for f in item['fields']:
            lines.append('| '+' | '.join(esc(x) for x in [f['direction'],f['path'],f['label'],f['raw_type'],f['required'] or '未知',f['description'],f['anchor']])+' |')
        if item['notes']:
            lines += ['', '## 正文说明', '', *[f'- {note["text"]}（{note["anchor"]}）' for note in item['notes']]]
        if slug == 'bill-query':
            lines += [
                '', '## 生成代码时如何取待核销金额', '',
                f'向 `POST {item["uri"]}` 传入单期 `bill_no`。`query2` 只选择请求路径。验签后，从本次业务响应的 `data.wait_charge_amt` 取值。生成代码时不要按接口名或账单状态赋固定金额，也不要把缺失值补成零。原 Word T57/R22 只记录金额格式。',
                '', '例如，同一个接口可返回 `"7.35"` 或 `"0.00"`。只有响应明确给出零值才展示零；字段缺失或为 null 时保留未知。支付结果另按验签后的 `status` 判断。',
                '', 'Java Demo 的 `queryBill` 已验签并解包，返回的 Map 就是业务 data。PHP 的 `queryBill` 和 Python 的 `query_bill` 也返回这一层。',
                '', '生成离线 Demo 时，按账单场景提供模拟响应。同一条 query2 路径下，默认 waiting 示例部分扣款，待核销金额为 `"8.00"`；paid 示例已全额扣款，返回 `"0.00"`；refunded 示例省略该字段。这些值只用于各自的样例，公共签验工具不能根据 URL 填金额。',
            ]
        if slug == 'sms-send-record':
            lines += ['', '普通账期在扣款前上送日志。FAQ 补充，首期显式启用绑卡即扣时，可先扣后补发短信并补报当期日志。[首扣短信与上报时序](faq.md)']
        if slug in ('refund','refund-query','notify-refund','notify-ics-refund'):
            lines += ['', '退款排障联读 [错误码表](refund-errors.md)，保留原始resp_code与resp_desc，重复错误码不能唯一确定原因。']
        lines += ['', '## 使用边界', '', '请求参数按本文档严格校验。同步响应、推送与交易异步字段表仅作资料参考，不作为接收校验条件。同步响应验签后返回解析后的完整data，不执行必填、类型、长度、日期、金额或请求一致性强校验，不强制转换金额。响应码成功不替代业务状态。通知入账仍检查身份关联、金额与幂等，详见状态参考；交易异步传输待确认。退款和停止订阅是不同操作。', '']
        outputs[f'huifu-subscription-pay/references/{slug}.md']='\n'.join(lines)
        overview += ['', f'<a id="{slug}"></a>', f'## {item["number"]} {item["title"]}', '', *lines[10:-3]]
    outputs['huifu-subscription-pay/references/field-catalog.md']='\n'.join(overview)+'\n'
    errors=[];category=''
    for rowno,row in enumerate(body[193].findall(W+'tr')):
        cells=[cell_text(c) for c in row.findall(W+'tc')]
        if len(cells)>=2 and re.fullmatch(r'[0-9]{8}',cells[0]):
            errors.append(dict(code=cells[0],description=cells[1],category=category,anchor=f'T193/R{rowno}',raw_cells=cells))
        elif cells:category=cells[0]
    error_page=['# 退款错误码', '', '来源：订阅支付API(9.15)末尾T193，逐条保留，包括重复码和重复行。该表不是完整成功/处理中码定义。', '', '| 分类 | resp_code | 原文说明 | 来源 |', '| --- | --- | --- | --- |']
    error_page += ['| '+' | '.join(esc(row[k]) for k in ('category','code','description','anchor'))+' |' for row in errors]
    error_page += ['', '22000004对应多个原因，必须保留实际resp_desc，不能仅凭code推断为“账单不存在”或“重复请求”。重复退款流水需用原refund_seq_id查单，不换流水自动重发。处理失败、余额不足、风控、超期或未开通权限均不触发自动资金重试。', '', '此表不证明所有失败都会进入后台推送；失败回调的resp_code形态仍需联调确认。退款最终业务状态以对应接口的trans_stat/pay_status判定；接口请求失败也不能据此抹掉原退款可能已经成功的事实。', '']
    outputs['huifu-subscription-pay/references/refund-errors.md']='\n'.join(error_page)
    blob=json.dumps({'schema_version':1,'common_fields':common,'errors':errors,'contracts':data},ensure_ascii=False,indent=2)+'\n'
    outputs['maintainer-contracts/subscription-field-contracts.json']=blob
    outputs['demos/php-subscription-pay/api_data/api_contract_data.json']=blob
    outputs['demos/python-subscription-pay/api_data/api_contract_data.json']=blob
    outputs['demos/java-subscription-pay/src/main/resources/api_data/api_contract_data.json']=blob
    spec=json.loads((ROOT/'skills-manifest.json').read_text())['skills']['huifu-subscription-pay']
    outputs['demos/php-subscription-pay/api_data/version_data.json']=json.dumps({'skill':'huifu-subscription-pay','version':spec['version'],'source_prefix':spec['skill_source_prefix']},indent=2)+'\n'
    outputs['demos/python-subscription-pay/api_data/version_data.json']=outputs['demos/php-subscription-pay/api_data/version_data.json']
    outputs['demos/java-subscription-pay/src/main/resources/api_data/version_data.json']=outputs['demos/php-subscription-pay/api_data/version_data.json']
    return outputs


def main():
    parser=argparse.ArgumentParser();parser.add_argument('--check',action='store_true');args=parser.parse_args()
    data=contracts()
    for name,text in products(data).items():
        p=ROOT/name
        if args.check:
            if not p.exists() or p.read_text()!=text:raise SystemExit(f'generated file differs: {name}')
        else:
            p.parent.mkdir(parents=True,exist_ok=True);p.write_text(text)
    print(f'{len(data)} contracts, {sum(len(x["fields"]) for x in data.values())} field paths; excluded sections 7, 8, 15, 17')


if __name__=='__main__':main()
