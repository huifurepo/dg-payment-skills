#!/usr/bin/env python3
"""Unpack outside the repository, build the source, and exercise the exact binary ZIP on existing JDKs."""
import argparse
import json
import os
import shutil
import stat
import subprocess
import tempfile
import zipfile
from pathlib import Path
from test_subscription_java import sha, reports, run, java_version

ROOT=Path(__file__).resolve().parents[1]


def unpack(archive,destination):
    proof=json.loads(archive.with_suffix('.provenance.json').read_text())
    assert sha(archive)==proof['archive_sha256']
    assert archive.with_suffix('.zip.sha256').read_text().split()[0]==proof['archive_sha256']
    with zipfile.ZipFile(archive) as z:
        assert set(z.namelist())==set(proof['files'])
        for entry in z.infolist():
            relative=Path(entry.filename)
            assert not relative.is_absolute() and '..' not in relative.parts and relative.parts[0]=='java-subscription-pay'
            assert not stat.S_ISLNK(entry.external_attr>>16)
            file=destination/relative
            file.parent.mkdir(parents=True,exist_ok=True)
            file.write_bytes(z.read(entry))
            assert sha(file)==proof['files'][entry.filename]
            file.chmod((entry.external_attr>>16)&0o777)
    return destination/'java-subscription-pay',proof


def main():
    parser=argparse.ArgumentParser();parser.add_argument('--dist',type=Path,default=ROOT/'dist');parser.add_argument('--matrix',type=Path,required=True);parser.add_argument('--output',type=Path,required=True);args=parser.parse_args()
    matrix=json.loads(args.matrix.read_text())
    assert matrix['passed'] and {r['jdk'] for r in matrix['builds']}=={8,11,17,21}
    result={'source_archive_sha256':sha(args.dist/'java-subscription-pay-1.0.0.zip'),'binary_archive_sha256':sha(args.dist/'java-subscription-pay-1.0.0-bin.zip'),'outside_repository':True,'jdk_environments':'existing installations','runs':[]}
    env={k:v for k,v in os.environ.items() if k not in ('PRI_KEY','SYS_PUB_KEY','appId','projectNo','templateId','huifuId','host')}
    with tempfile.TemporaryDirectory(prefix='hf-subscription-java-package-') as directory:
        root=Path(directory)
        source,_=unpack(args.dist/'java-subscription-pay-1.0.0.zip',root/'source')
        binary,proof=unpack(args.dist/'java-subscription-pay-1.0.0-bin.zip',root/'binary')
        jdk21=Path(next(r['java_home'] for r in matrix['builds'] if r['jdk']==21))
        command=[source/'mvnw','-B','-ntp','-s',source/'.mvn/settings.xml','-Pmaintainer-tests','-Dsubscription.test.root='+str(ROOT/'tests/subscription'),'verify']
        log=root/'source-verify.log';run(command,source,dict(env,JAVA_HOME=str(jdk21)),log)
        suites=reports(source/'target/surefire-reports')+reports(source/'target/failsafe-reports')
        result['source_build']={'jdk':21,'command':[str(x) for x in command], 'tests_location':'external repository maintainer suite','exit_code':0,'tests':sum(s['tests'] for s in suites),'suites':suites,'log_sha256':sha(log)}
        artifact=binary/'java-subscription-pay-1.0.0.jar'
        assert sha(artifact)==matrix['artifact_sha256']==sha(source/'target'/artifact.name)
        # The test runner is a test tool only; all production classes/resources/dependencies come from the ZIP.
        console=ROOT/'.tmp/subscription-java/matrix/runtime/test-tools/junit-platform-console-standalone-1.14.4.jar'
        cp=os.pathsep.join(str(p) for p in [console,artifact,binary/'lib/*',source/'target/test-classes'])
        for build in matrix['builds']:
            home=Path(build['java_home']); java,major,version=java_version(home)
            destination=root/f'jdk{major}-reports';log=root/f'jdk{major}-binary.log'
            command=[java,'-Dsubscription.artifact='+str(artifact),'-cp',cp,'org.junit.platform.console.ConsoleLauncher','execute','--disable-banner','--disable-ansi-colors','--select-class=com.huifu.subscription.util.WireIT','--select-class=com.huifu.subscription.util.CliIT','--fail-if-no-tests','--details=summary','--reports-dir='+str(destination)]
            run(command,binary,dict(env,JAVA_HOME=str(home)),log)
            suites=reports(destination);total=sum(s['tests'] for s in suites)
            expected=sum(s['tests'] for s in result['source_build']['suites'] if s['suite'].endswith(('.WireIT','.CliIT')))
            assert expected>0 and total==expected
            # Exercise executable mode and relative JAR/lib lookup, not just java -jar.
            launch=subprocess.run([str(binary/'bin/run.sh'),'BillQueryDemo','--scenario','paid'],cwd=root,env=dict(env,JAVA_HOME=str(home)),capture_output=True,text=True,check=True,timeout=60)
            assert 'ALREADY_CHARGE' in launch.stdout
            result['runs'].append({'jdk':major,'runtime':version,'artifact_sha256':sha(artifact),'exit_code':0,'integration_tests':total,'launcher_BillQueryDemo':'passed','suites':suites,'log_sha256':sha(log)})
            print(f'PASS binary ZIP JDK {major}: {total} integration groups plus shell launcher',flush=True)
        # Ensure verification did not alter any shipped bytes.
        for name,digest in proof['files'].items():assert sha(root/'binary'/name)==digest
    result['passed']=True
    args.output.parent.mkdir(parents=True,exist_ok=True);args.output.write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n')
    print('PASS source and binary ZIPs outside repository')


if __name__=='__main__':main()
