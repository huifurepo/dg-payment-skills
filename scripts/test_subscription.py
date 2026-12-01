#!/usr/bin/env python3
"""Run external PHP maintainer tests and every standalone demo; no gateway calls."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile

ROOT=Path(__file__).resolve().parents[1]
DEFAULT_DEMO=ROOT/'demos/php-subscription-pay'

def main():
    parser=argparse.ArgumentParser();parser.add_argument('--php',default='php');parser.add_argument('--demo-root',type=Path,default=DEFAULT_DEMO)
    parser.add_argument('--output',type=Path,default=ROOT/'.tmp/subscription-build/runtime-results.json');args=parser.parse_args()
    demo=args.demo_root.resolve();runs=[]
    env={k:v for k,v in os.environ.items() if k not in ('PRI_KEY','SYS_PUB_KEY','appId','projectNo','templateId','huifuId','host')}
    env['SUBSCRIPTION_DEMO_ROOT']=str(demo)
    def run(script,arguments=(),expected=0,cwd=None):
        result=subprocess.run([args.php,str(script),*arguments],cwd=cwd or demo,env=env,capture_output=True,text=True,timeout=120)
        runs.append(dict(version='host',script=str(script),arguments=list(arguments),expected_exit=expected,exit_code=result.returncode,stdout=result.stdout,stderr=result.stderr))
        print(f'PHP {Path(script).name} {" ".join(arguments)}: {result.returncode}',flush=True)
        args.output.parent.mkdir(parents=True,exist_ok=True);args.output.write_text(json.dumps(runs,ensure_ascii=False,indent=2)+'\n')
        if result.returncode!=expected:raise RuntimeError(result.stdout+result.stderr)
    for path in sorted(demo.rglob('*.php')):
        result=subprocess.run([args.php,'-l',str(path)],capture_output=True,text=True,check=True)
    for file in ('protocol.php','decimal-response.php','document-review.php','headers.php','demos.php'):
        run(ROOT/'tests/subscription/php'/file)
    with tempfile.TemporaryDirectory(prefix='subscription-php-launch-') as outside:
        for script in sorted((demo/'demo').glob('*Demo.php')):run(script,cwd=outside)
        run(demo/'demo/BillQueryDemo.php',['--live'],1,cwd=outside)
        run(demo/'demo/BillQueryDemo.php',['--request','missing.json'],1,cwd=outside)
        for scenario in ('business-failed','invalid-signature'):
            run(demo/'demo/BindCardAsynDemo.php',['--scenario',scenario],1,cwd=outside)
    print(f'PASS {len(runs)} checks; all Demo files start independently outside their project folder')

if __name__=='__main__':main()
