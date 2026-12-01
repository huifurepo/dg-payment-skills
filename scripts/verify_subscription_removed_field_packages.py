#!/usr/bin/env python3
"""Verify excluded fields/APIs are absent and run extracted PHP/Python packages."""
import argparse
import hashlib
import io
import json
import os
import subprocess
import tempfile
import sys
import zipfile
from datetime import date
from pathlib import Path
from validation_runtime import require_assertions_enabled

require_assertions_enabled()
ROOT=Path(__file__).resolve().parents[1]
REMOVED=(b'trx_device_info_str',b'trx_contract_info_str')
REMOVED_APIS=(b'template-preview',b'template-query',b'template-create',b'previewTemplate',b'queryTemplate',b'createTemplate',b'preview_template',b'query_template',b'create_template',b'addTemplate',b'cycle_date_flag',b'template_period_count',b'first_charge_times',b'other_cycle_flag',b'template_type')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--php', required=True)
    parser.add_argument('--python', required=True)
    parser.add_argument('--dist', type=Path, default=ROOT/'dist')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    sha=lambda raw:hashlib.sha256(raw).hexdigest()
    report={'date':date.today().isoformat(),'archives':{},'runs':[],'live_gateway':False}
    env={k:v for k,v in os.environ.items() if k not in ('PRI_KEY','SYS_PUB_KEY','appId','projectNo','templateId','huifuId','host')}
    with tempfile.TemporaryDirectory(prefix='kac-clean-packages-') as tmp:
        root=Path(tmp)
        for language in ('java','java-bin','php','python'):
            stem='java-subscription-pay-1.0.0-bin' if language=='java-bin' else language+'-subscription-pay-1.0.0'
            archive=args.dist/(stem+'.zip');proof=json.loads(archive.with_suffix('.provenance.json').read_text())
            assert sha(archive.read_bytes())==proof['archive_sha256']
            with zipfile.ZipFile(archive) as z:
                assert set(z.namelist())==set(proof['files'])
                for name in z.namelist():
                    raw=z.read(name);assert sha(raw)==proof['files'][name]
                    assert not set(Path(name).parts) & {'examples','fixtures','tests','test_data','public','subscription_demo','config'}
                    assert not name.endswith(('.db','.sqlite','.pem','.key'))
                    if language=='php': assert 'src' not in Path(name).parts
                    if not name.endswith('.jar'):
                        assert not any(token in raw for token in (b'KAC_',b'HUIFU_SKILL_SOURCE',b'pdo_sqlite',b'sqlite-jdbc',b'Inbox'))
                    assert not any(field in raw for field in REMOVED+REMOVED_APIS),name
                    if name.endswith('.jar') and '/lib/' not in name:
                        with zipfile.ZipFile(io.BytesIO(raw)) as jar:
                            for entry in jar.namelist():assert not any(field in jar.read(entry) for field in REMOVED+REMOVED_APIS),(name,entry)
                    if language in ('php','python'):
                        relative=Path(name);assert not relative.is_absolute() and '..' not in relative.parts
                        file=root/relative;file.parent.mkdir(parents=True,exist_ok=True);file.write_bytes(raw)
            report['archives'][archive.name]={'sha256':proof['archive_sha256'],'removed_field_occurrences':0,'removed_api_occurrences':0,'file_hashes_verified':len(proof['files'])}
        for language, executable in (('php',args.php),('python',args.python)):
            evidence=root/(language+'-tests.json')
            script='test_subscription.py' if language=='php' else 'test_subscription_python.py'
            command=[sys.executable,'-B',str(ROOT/'scripts'/script),'--'+language,str(Path(executable).resolve()),
                     '--demo-root',str(root/(language+'-subscription-pay')),'--output',str(evidence)]
            proc=subprocess.run(command,cwd=root,env=env,capture_output=True,text=True,timeout=300)
            if proc.returncode:raise RuntimeError(proc.stdout+proc.stderr)
            result=json.loads(evidence.read_text())
            report['runs'].append({'language':language,'command':command,'exit_code':0,'evidence':result,
                                  'output_sha256':sha((proc.stdout+proc.stderr).encode())})
            print('PASS extracted '+language+': full maintainer suite and independent entrypoints',flush=True)
    report['passed']=True
    args.output.parent.mkdir(parents=True,exist_ok=True);args.output.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
    print('PASS all four demo ZIPs: removed fields and APIs absent; archive member hashes verified')


if __name__=='__main__':main()
