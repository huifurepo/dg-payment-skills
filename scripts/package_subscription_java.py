#!/usr/bin/env python3
"""Package the tested Java source and unchanged runtime JARs, with byte-bound evidence."""
import argparse
import hashlib
import json
import os
import subprocess
import zipfile
from pathlib import Path
from test_subscription_java import source_files
from validation_runtime import require_assertions_enabled

require_assertions_enabled()
ROOT=Path(__file__).resolve().parents[1]
DEMO=ROOT/'demos/java-subscription-pay'
TOP={'pom.xml','mvnw','mvnw.cmd','README.md','LICENSE','THIRD-PARTY.md','.env.example','.gitignore'}
DIRS={'src':{'.java','.json'},'bin':{'.sh','.cmd'},'.mvn':{'.xml','.properties'}}


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def archive(output,stem,files,evidence,version,kind):
    path=output/(stem+'.zip')
    with zipfile.ZipFile(path,'w') as z:
        for name,raw in sorted(files.items()):
            info=zipfile.ZipInfo('java-subscription-pay/'+name,date_time=(1980,1,1,0,0,0))
            info.compress_type=zipfile.ZIP_DEFLATED
            info.external_attr=(0o100755 if name in ('mvnw','bin/run.sh') else 0o100644)<<16
            z.writestr(info,raw)
    digest=sha(path.read_bytes())
    path.with_suffix('.zip.sha256').write_text(digest+'  '+path.name+'\n')
    proof={'schema_version':1,'artifact':path.name,'language':'java','kind':kind,'version':version,'archive_sha256':digest,
           'source_commit':subprocess.check_output(['git','rev-parse','HEAD'],cwd=ROOT,text=True).strip(),
           'source_dirty':bool(subprocess.check_output(['git','status','--porcelain'],cwd=ROOT,text=True)),
           'candidate':True,'jdk_validation_majors':[8,11,17,21],
           'spec_sha256':sha((ROOT/'maintainer-contracts/subscription-java-demo-spec.md').read_bytes()),
           'readability_spec_sha256':sha((ROOT/'maintainer-contracts/subscription-demo-readability-spec-2026-11-15.md').read_bytes()),
           'cleanup_plan_sha256':sha((ROOT/'maintainer-contracts/subscription-demo-cleanup-plan-2026-11-15.md').read_bytes()),
           'flat_demo_spec_sha256':sha((ROOT/'maintainer-contracts/subscription-flat-demo-spec-2026-11-15.md').read_bytes()),
           'source_lock_sha256':sha((ROOT/'maintainer-contracts/subscription-source-lock.json').read_bytes()),
           'test_evidence':{'path':str(evidence),'sha256':sha(evidence.read_bytes())},
           'files':{'java-subscription-pay/'+name:sha(raw) for name,raw in sorted(files.items())}}
    path.with_suffix('.provenance.json').write_text(json.dumps(proof,ensure_ascii=False,indent=2)+'\n')
    with zipfile.ZipFile(path) as z:
        assert set(z.namelist())==set(proof['files'])
        assert all(sha(z.read(name))==digest for name,digest in proof['files'].items())
    print(f'PASS candidate {kind}: {path} ({len(files)} files)')


def main():
    p=argparse.ArgumentParser();p.add_argument('--output-dir',type=Path,required=True);p.add_argument('--evidence',type=Path,required=True);args=p.parse_args()
    report=json.loads(args.evidence.read_text())
    if not report.get('passed') or report['source_files']!=source_files():
        raise ValueError('Stale or failed Java source evidence')
    for kind in ('builds','same_artifact_runs'):
        if {r['jdk'] for r in report[kind]}!={8,11,17,21} or any(r['exit_code'] or r['tests']<=0 for r in report[kind]):
            raise ValueError('Four-JDK evidence required')
    version=json.loads((ROOT/'skills-manifest.json').read_text())['skills']['huifu-subscription-pay']['version']
    files={}
    for path in sorted(DEMO.rglob('*')):
        rel=path.relative_to(DEMO)
        if rel.parts[0]=='target':continue
        if path.is_symlink():raise ValueError('Symlink in source')
        if not path.is_file():continue
        name=rel.as_posix()
        if name not in TOP and (rel.parts[0] not in DIRS or path.suffix not in DIRS[rel.parts[0]]):
            raise ValueError('Unexpected Java source file: '+name)
        files[name]=path.read_bytes()
    args.output_dir.mkdir(parents=True,exist_ok=True)
    binary={name:files[name] for name in ('README.md','LICENSE','THIRD-PARTY.md','.env.example','bin/run.sh','bin/run.cmd')}
    for name,metadata in report['runtime_jars'].items():
        path=DEMO/'target'/name
        raw=path.read_bytes()
        if sha(raw)!=metadata['sha256']:raise ValueError('Runtime differs from tested artifact: '+name)
        binary[name]=raw
        with zipfile.ZipFile(path) as jar:
            if name.startswith('lib/'):
                legal=[n for n in jar.namelist() if not n.endswith('/') and 'META-INF/' in n and any(t in Path(n).name.upper() for t in ('LICENSE','NOTICE','COPYING'))]
                if not legal:raise ValueError('Dependency missing license: '+name)
                for item in legal:binary['licenses/'+path.stem+'/'+item]=jar.read(item)
            else:
                assert jar.read('api_data/api_contract_data.json')==files['src/main/resources/api_data/api_contract_data.json']
                assert jar.read('api_data/version_data.json')==files['src/main/resources/api_data/version_data.json']
                assert not any(n.endswith('Test.class') or n.endswith('IT.class') or n.endswith('.pem') for n in jar.namelist())
    if set((DEMO/'target/lib').glob('*.jar'))!={DEMO/'target'/n for n in report['runtime_jars'] if n.startswith('lib/')}:
        raise ValueError('Unexpected runtime JAR')
    binary['dependencies.json']=(json.dumps({'version':version,'artifact_sha256':report['artifact_sha256'],'jars':report['runtime_jars'],'dependency_tree':report['dependency_tree']},ensure_ascii=False,indent=2)+'\n').encode()
    archive(args.output_dir,'java-subscription-pay-'+version,files,args.evidence,version,'source')
    archive(args.output_dir,'java-subscription-pay-'+version+'-bin',binary,args.evidence,version,'binary')


if __name__=='__main__':main()
