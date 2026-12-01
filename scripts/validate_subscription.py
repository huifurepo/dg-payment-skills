#!/usr/bin/env python3
"""Independently audit KAC source rows, paths, exclusions and registration."""
import copy
import hashlib
import json
import re
import subprocess
import sys
import xml.etree.ElementTree as E
from pathlib import Path
from validation_runtime import require_assertions_enabled

require_assertions_enabled()

ROOT=Path(__file__).resolve().parents[1]
W={'w':'http://schemas.openxmlformats.org/wordprocessingml/2006/main'}
# Independently reviewed source coordinates (not imported from the generator).
LAYOUT={
 1:(44,[(1,18,'request'),(21,29,'response'),(31,45,'async')],40,'multi_period_info_details'),
 2:(47,[(1,3,'request'),(6,30,'response')],24,'multi_period_info_details'),
 3:(51,[(1,3,'request'),(6,30,'response')],23,'multi_period_info_details'),
 4:(57,[(1,3,'request'),(6,28,'response')],None,None),
 5:(63,[(1,3,'request'),(6,10,'response')],None,None),
 6:(68,[(1,3,'request'),(6,12,'response')],None,None),
 9:(80,[(1,6,'request'),(9,19,'response'),(21,32,'async')],None,None),
 10:(84,[(1,3,'request'),(5,16,'response')],None,None),
 11:(93,[(1,26,'push')],20,'multi_period_info_details'),
 12:(100,[(1,17,'push')],None,None),
 13:(109,[(1,15,'push')],None,None),
 14:(116,[(1,24,'push')],20,'bill_infos'),
 16:(173,[(1,8,'request'),(12,15,'response')],None,None),
 18:(183,[(1,19,'push')],None,None),
}
NARRATIVE={1:[42],4:[56],6:[67],11:[90,91],12:[97,98],13:[104,105,106,107],14:[113,114],16:[169,170,171,172],18:[181,182]}

def source_fields():
    root=E.parse(ROOT/'maintainer-contracts/official-sources/subscription/2026-11-15/document.xml').getroot()
    body=root.find('w:body',W)
    expected={}
    for number,(table,ranges,child_start,parent) in LAYOUT.items():
        for rowno,row in enumerate(body[table].findall('w:tr',W)):
            cells=['\n'.join(''.join(t.text or '' for t in p.findall('.//w:t',W)) for p in c.findall('w:p',W)).strip() for c in row.findall('w:tc',W)]
            if len(cells)!=5 or not re.fullmatch('[a-z][a-z0-9_]*',cells[1]):continue
            directions=[d for first,last,d in ranges if first<=rowno<=last]
            assert len(directions)==1,(number,rowno)
            raw=cells[2];match=re.search('(变长|定长)([0-9]+)位',raw)
            path=(parent+'[].' if child_start and rowno>=child_start else '')+cells[1]
            expected[(number,f'T{table}/R{rowno}')]=dict(direction=directions[0],path=path,name=cells[1],label=cells[0],raw_type=raw,required=cells[3],description=cells[4],length=int(match[2]) if match else None,fixed=bool(match and match[1]=='定长'),container='array' if raw.startswith('List<') else None,anchor=f'T{table}/R{rowno}',raw_cells=cells)
    wait_amount = expected[(4,'T57/R22')]
    assert wait_amount['path']=='wait_charge_amt' and wait_amount['direction']=='response'
    wait_amount['raw_type']='string'
    wait_amount['description']='读取本次验签通过的响应 data.wait_charge_amt，原样保留金额字符串。缺失或 null 表示金额未知。'
    common=[]
    for table,direction in [(15,'request'),(18,'response')]:
        for rowno,row in enumerate(body[table].findall('w:tr',W)[1:],1):
            cells=['\n'.join(''.join(t.text or '' for t in p.findall('.//w:t',W)) for p in c.findall('w:p',W)).strip() for c in row.findall('w:tc',W)]
            common.append(dict(direction=direction,raw_cells=cells,anchor=f'T{table}/R{rowno}'))
    return expected,common

def validate_fields(payload):
    expected,common=source_fields()
    actual={}
    for c in payload['contracts'].values():
        for f in c['fields']:
            key=(c['number'],f['anchor'])
            if key in actual:raise ValueError('Duplicate source anchor')
            actual[key]=f
    if actual!=expected or payload['common_fields']!=common:raise ValueError('Source field full-attribute mismatch')
    if len(actual)!=294 or len(common)!=6:raise ValueError('Unexpected field total')

def validate_context(payload):
    if payload['contracts']['bill-query']['uri']!='/kac-institutepay-ser/api/bill/query2':
        raise ValueError('Incorrect bill query endpoint')
    root=E.parse(ROOT/'maintainer-contracts/official-sources/subscription/2026-11-15/document.xml').getroot()
    body=root.find('w:body',W)
    for contract in payload['contracts'].values():
        expected=[dict(anchor=f'P{n}',text=''.join(t.text or '' for t in body[n].findall('.//w:t',W)).strip()) for n in NARRATIVE.get(contract['number'],[])]
        if contract['notes']!=expected:raise ValueError('Narrative source mismatch')
    expected=[];category=''
    for n,row in enumerate(body[193].findall('w:tr',W)):
        cells=['\n'.join(''.join(t.text or '' for t in p.findall('.//w:t',W)) for p in c.findall('w:p',W)).strip() for c in row.findall('w:tc',W)]
        if len(cells)>=2 and re.fullmatch('[0-9]{8}',cells[0]):expected.append(dict(code=cells[0],description=cells[1],category=category,anchor=f'T193/R{n}',raw_cells=cells))
        elif cells:category=cells[0]
    if payload['errors']!=expected or len(expected)!=21:raise ValueError('Error catalog source mismatch')

def main():
    lock=json.loads((ROOT/'maintainer-contracts/subscription-source-lock.json').read_text())
    # Original uploads are optional in distributed checkouts; audit them when present.
    for item in lock['original_sources']:
        uploaded=ROOT/item['path']
        if uploaded.is_file():
            assert hashlib.sha256(uploaded.read_bytes()).hexdigest()==item['sha256'],uploaded
    for path,digest in lock['files'].items():
        if hashlib.sha256((ROOT/path).read_bytes()).hexdigest()!=digest:raise ValueError('Locked source changed: '+path)
    source=ROOT/'maintainer-contracts/subscription-field-contracts.json'
    payload=json.loads(source.read_text());validate_fields(payload);validate_context(payload)
    numbers={c['number'] for c in payload['contracts'].values()}
    assert numbers==set(LAYOUT) and not numbers&{7,8,15,17}
    assert sum(c['method'] is not None for c in payload['contracts'].values())==9
    assert sum(c['msg_type'] is not None for c in payload['contracts'].values())==5
    assert source.read_bytes()==(ROOT/'demos/php-subscription-pay/api_data/api_contract_data.json').read_bytes()
    assert source.read_bytes()==(ROOT/'demos/python-subscription-pay/api_data/api_contract_data.json').read_bytes()
    assert source.read_bytes()==(ROOT/'demos/java-subscription-pay/src/main/resources/api_data/api_contract_data.json').read_bytes()
    # These undocumented fields are removed from all shipped demos, including docs/tests.
    removed=('trx_device_info_str','trx_contract_info_str')
    removed_apis=('template-preview','template-query','template-create','previewTemplate','queryTemplate','createTemplate','preview_template','query_template','create_template','addTemplate','cycle_date_flag','template_period_count','first_charge_times','other_cycle_flag','template_type')
    assert not any(f['name'] in removed for f in payload['contracts']['subscription-open']['fields'])
    assert not any(f['name']=='alias_labels' and f['direction']=='request' for f in payload['contracts']['subscription-open']['fields'])
    assert all(f['required'] not in ('必填','Y') for f in payload['contracts']['bill-query']['fields'] if f['name'] in ('contact_name','contact_mobile'))
    for file in (ROOT/'huifu-subscription-pay').rglob('*.md'):
        assert not any(token in file.read_text() for token in removed_apis),file
    for language in ('java','php','python'):
        demo=ROOT/f'demos/{language}-subscription-pay'
        for file in demo.rglob('*'):
            if file.is_file() and not set(file.relative_to(demo).parts)&{'target','__pycache__','build','.venv'} and file.suffix in ('.java','.php','.py','.md','.json'):
                assert not any(field in file.read_text() for field in removed),file
                assert not any(token in file.read_text() or token in file.name for token in removed_apis),file
    for mutation in ['delete','description','length','parent','required']:
        changed=copy.deepcopy(payload);fields=changed['contracts']['subscription-open']['fields']
        if mutation=='delete':fields.pop()
        elif mutation=='parent':fields[-1]['path']='wrong_parent.'+fields[-1]['name']
        else:fields[0][mutation]='corrupted'
        try:validate_fields(changed)
        except ValueError:pass
        else:raise AssertionError('Validator accepted '+mutation)
    for mutation in ('note','error'):
        changed=copy.deepcopy(payload)
        if mutation=='note':changed['contracts']['bill-stop']['notes']=[]
        else:changed['errors'].pop()
        try:validate_context(changed)
        except ValueError:pass
        else:raise AssertionError('Validator accepted context '+mutation)
    subprocess.run([sys.executable,str(ROOT/'scripts/generate_subscription_contracts.py'),'--check'],check=True)
    manifest=json.loads((ROOT/'skills-manifest.json').read_text());spec=manifest['skills']['huifu-subscription-pay']
    assert spec['domain']=='subscription' and spec['version']=='1.0.0' and 'sdk_source_lock' not in spec
    version=json.loads((ROOT/'demos/php-subscription-pay/api_data/version_data.json').read_text())
    assert version=={'skill':'huifu-subscription-pay','version':spec['version'],'source_prefix':spec['skill_source_prefix']}
    assert version==json.loads((ROOT/'demos/python-subscription-pay/api_data/version_data.json').read_text())
    assert version==json.loads((ROOT/'demos/java-subscription-pay/src/main/resources/api_data/version_data.json').read_text())
    assert spec['skill_source_prefix']=='hfss'
    source_value=spec['skill_source_prefix']+'/'+spec['version']
    for name in ['SKILL.md','references/shared-request-header-policy.md','references/skill-version-policy.md','references/protocol-and-crypto.md','references/php-integration.md','references/java-integration.md','references/python-integration.md','references/language-support.md']:
        content=(ROOT/'huifu-subscription-pay'/name).read_text()
        assert source_value in content and '不默认附加' not in content,name
        assert 'jpt-x-skill-huifu_id' in content and 'sys_id' in content,name
    assert source_value in (ROOT/'demos/php-subscription-pay/.env.example').read_text()
    assert source_value in (ROOT/'demos/php-subscription-pay/README.md').read_text()
    assert source_value in (ROOT/'demos/python-subscription-pay/README.md').read_text()
    for language in ('java','php','python'):
        assert 'jpt-x-skill-huifu_id' in (ROOT/f'demos/{language}-subscription-pay/README.md').read_text()
        assert source_value in (ROOT/f'demos/{language}-subscription-pay/README.md').read_text()
    refs=json.loads((ROOT/spec['reference_manifest']).read_text())['references']
    for path in (ROOT/'demos/php-subscription-pay').rglob('*'):
        if path.is_file() and path.suffix in ('.php','.json'):
            assert '/contract/legacy/card/receive' not in path.read_text(),path
    for path in (ROOT/'demos/python-subscription-pay').rglob('*'):
        if path.is_file() and path.suffix in ('.py','.json'):
            assert '/contract/legacy/card/receive' not in path.read_text(),path
    for path in (ROOT/'demos/java-subscription-pay/src').rglob('*'):
        if path.is_file() and path.suffix in ('.java','.json'):
            assert '/contract/legacy/card/receive' not in path.read_text(),path
    pom=E.parse(ROOT/'demos/java-subscription-pay/pom.xml').getroot()
    ns={'m':'http://maven.apache.org/POM/4.0.0'}
    assert pom.find('m:version',ns).text==spec['version']
    assert pom.find('m:properties/m:maven.compiler.release',ns).text=='8'
    assert not any('SNAPSHOT' in (v.text or '') for v in pom.findall('.//m:version',ns))
    cases=json.loads((ROOT/'tests/regression/subscription.json').read_text())
    assert len(cases)==16 and all(c['reference'] in refs for c in cases)
    cross=json.loads((ROOT/'tests/regression/subscription-cross-route.json').read_text())
    assert len(cross)==4 and all(set(c['skills'])<=set(manifest['skills']) for c in cross)
    # These are fixture/coverage checks, not real-model behavioral execution.
    assert 'shared-request-header-policy.md' in refs
    vectors=json.loads((ROOT/'tests/subscription/test_data/crypto_vectors_data.json').read_text())
    decimal_vectors=(ROOT/'tests/subscription/test_data/decimal_response_vectors_data.json').read_bytes()
    assert len(json.loads(decimal_vectors)['cases'])==12
    assert 'response-decimals-and-signatures.md' in refs
    page=(ROOT/'huifu-subscription-pay/references/canonical-json-vectors.md').read_text()
    blocks=re.findall(r'```json\n(.*?)\n```\n\ncanonical:\n```text\n(.*?)\n```',page,re.S)
    assert len(blocks)==5 and blocks==[(v['input'],v['canonical']) for v in vectors]
    print('PASS subscription: 294 business + 6 envelope fields, narrative + 21 error rows, 7 mutation rejections, 9+5 coverage, 16+4 regression fixtures; default source '+source_value+' matches packaged version')

if __name__=='__main__':main()
