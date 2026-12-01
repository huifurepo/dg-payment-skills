#!/usr/bin/env python3
"""Run external Python maintenance tests plus every direct-file and module entry."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
ROOT=Path(__file__).resolve().parents[1]

def main():
    p=argparse.ArgumentParser();p.add_argument('--python',default=sys.executable);p.add_argument('--demo-root',type=Path,default=ROOT/'demos/python-subscription-pay')
    p.add_argument('--output',type=Path,default=ROOT/'.tmp/subscription-python/runtime-results.json');args=p.parse_args()
    if '/' in args.python:args.python=str(Path(args.python).resolve())
    demo=args.demo_root.resolve()
    env={k:v for k,v in os.environ.items() if k not in ('PRI_KEY','SYS_PUB_KEY','appId','projectNo','templateId','huifuId','host')}
    env['PYTHONDONTWRITEBYTECODE']='1'
    # Also applies when the developer package is extracted outside the repository.
    env['PYTHONPATH']=str(demo)
    version=json.loads(subprocess.check_output([args.python,'-c','import sys,cryptography,json;print(json.dumps({"python":sys.version,"cryptography":cryptography.__version__}))'],text=True))
    report={'runtime':version,'runs':[],'live_gateway':False,'tests_location':'repository tests/subscription/python; excluded from developer package'}
    def run(command,cwd):
        result=subprocess.run([args.python,'-B',*command],cwd=cwd,env=env,capture_output=True,text=True,timeout=120)
        report['runs'].append(dict(command=command,exit_code=result.returncode,stdout=result.stdout,stderr=result.stderr))
        print('Python '+' '.join(command)+': '+str(result.returncode),flush=True)
        args.output.parent.mkdir(parents=True,exist_ok=True);args.output.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
        if result.returncode:raise RuntimeError(result.stdout+result.stderr)
    run(['-m','unittest','discover','-s',str(ROOT/'tests/subscription/python'),'-v'],demo)
    with tempfile.TemporaryDirectory(prefix='subscription-python-launch-') as outside:
        for path in sorted((demo/'demo').glob('*_demo.py')):
            # Direct-file startup must not depend on PYTHONPATH or working directory.
            saved=env.pop('PYTHONPATH');run([str(path)],outside);env['PYTHONPATH']=saved
            run(['-m','demo.'+path.stem],demo)
    print(f'PASS {len(report["runs"])} programs; every demo supports direct-file and module startup')

if __name__=='__main__':main()
