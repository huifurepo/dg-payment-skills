#!/usr/bin/env python3
"""Package only the standalone, credential-free demo source and bind its bytes."""
import argparse
import hashlib
import json
import subprocess
import zipfile
from pathlib import Path
from validation_runtime import require_assertions_enabled

require_assertions_enabled()

ROOT=Path(__file__).resolve().parents[1]
DEMO=ROOT/'demos/php-subscription-pay'
TOP_FILES={'README.md','LICENSE','.env.example','.gitignore'}
DIRS={'demo','util','api_data'}

def main():
    p=argparse.ArgumentParser();p.add_argument('--language',choices=('php','python'),default='php');p.add_argument('--output-dir',type=Path,required=True);p.add_argument('--evidence',type=Path,required=True);args=p.parse_args()
    demo=ROOT/f'demos/{args.language}-subscription-pay'
    evidence=json.loads(args.evidence.read_text())
    runs=evidence if isinstance(evidence,list) else evidence.get('runs',[])
    if not runs or any(row['exit_code']!=row.get('expected_exit',0) for row in runs):
        raise ValueError('Complete passing test evidence is required')
    top_files=TOP_FILES if args.language=='php' else TOP_FILES | {'requirements.txt'}
    dirs=DIRS
    version=json.loads((ROOT/'skills-manifest.json').read_text())['skills']['huifu-subscription-pay']['version']
    files={}
    for path in sorted(demo.rglob('*')):
        if not path.is_file():continue
        relative=path.relative_to(demo)
        if any(part in ('__pycache__','.venv','build') or part.endswith('.egg-info') for part in relative.parts):continue
        if relative.parts[0] not in dirs and relative.as_posix() not in top_files:raise ValueError('Unexpected demo file: '+str(relative))
        if args.language=='python' and relative.parts[0] in dirs and path.suffix not in ('.py','.json'):
            raise ValueError('Unexpected Python package resource: '+str(relative))
        if path.suffix in ('.pem','.key','.sqlite','.db','.zip') or path.is_symlink():raise ValueError('Credential/runtime file in demo')
        files[args.language+'-subscription-pay/'+relative.as_posix()]=path.read_bytes()
    args.output_dir.mkdir(parents=True,exist_ok=True);archive=args.output_dir/f'{args.language}-subscription-pay-{version}.zip'
    with zipfile.ZipFile(archive,'w') as z:
        for name,data in files.items():
            info=zipfile.ZipInfo(name,date_time=(1980,1,1,0,0,0));info.compress_type=zipfile.ZIP_DEFLATED;info.external_attr=0o100644<<16;z.writestr(info,data)
    sha=lambda b:hashlib.sha256(b).hexdigest()
    digest=sha(archive.read_bytes());archive.with_suffix('.zip.sha256').write_text(digest+'  '+archive.name+'\n')
    status=subprocess.check_output(['git','status','--porcelain'],cwd=ROOT,text=True)
    proof={'schema_version':1,'artifact':archive.name,'version':version,'language':args.language,'archive_sha256':digest,'source_commit':subprocess.check_output(['git','rev-parse','HEAD'],cwd=ROOT,text=True).strip(),'source_dirty':bool(status),'candidate':True,'spec_sha256':sha((ROOT/'maintainer-contracts/subscription-payment-spec.md').read_bytes()),'source_lock_sha256':sha((ROOT/'maintainer-contracts/subscription-source-lock.json').read_bytes()),'test_evidence':{'path':str(args.evidence),'sha256':sha(args.evidence.read_bytes())},'files':{name:sha(data) for name,data in files.items()}}
    proof['readability_spec_sha256']=sha((ROOT/'maintainer-contracts/subscription-demo-readability-spec-2026-11-15.md').read_bytes())
    proof['cleanup_plan_sha256']=sha((ROOT/'maintainer-contracts/subscription-demo-cleanup-plan-2026-11-15.md').read_bytes())
    proof['flat_demo_spec_sha256']=sha((ROOT/'maintainer-contracts/subscription-flat-demo-spec-2026-11-15.md').read_bytes())
    archive.with_suffix('.provenance.json').write_text(json.dumps(proof,ensure_ascii=False,indent=2)+'\n')
    with zipfile.ZipFile(archive) as z:
        assert set(z.namelist())==set(files)
        assert all(sha(z.read(name))==proof['files'][name] for name in files)
    print(f'Candidate demo package verified: {archive} ({len(files)} files)')

if __name__=='__main__':main()
