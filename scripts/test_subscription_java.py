#!/usr/bin/env python3
"""Build on existing JDKs and run the SAME Java 8 artifact on each; never download JDKs."""
import argparse
import hashlib
import json
import os
import platform
import re
import shutil
import subprocess
import sys
import xml.etree.ElementTree as ET
import zipfile
from pathlib import Path
from validation_runtime import require_assertions_enabled

require_assertions_enabled()
ROOT = Path(__file__).resolve().parents[1]
DEMO = ROOT/'demos/java-subscription-pay'


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def source_files():
    paths=[p for p in DEMO.rglob('*') if p.is_file() and (
        p.relative_to(DEMO).parts[0] in ('src','.mvn') or p.parent==DEMO and p.name in ('pom.xml','mvnw','mvnw.cmd'))]
    paths += [p for directory in ('java','test_data') for p in (ROOT/'tests/subscription'/directory).rglob('*') if p.is_file()]
    return {p.relative_to(ROOT).as_posix():sha(p) for p in sorted(paths)}


def reports(folder):
    suites = []
    for file in sorted(folder.glob('TEST-*.xml')):
        root = ET.parse(file).getroot()
        if root.tag != 'testsuite':
            raise ValueError('Unexpected test report')
        row = {k:int(root.get(k, '0')) for k in ('tests','failures','errors','skipped')}
        row['suite'] = root.get('name')
        suites.append(row)
    if not suites or sum(r['tests'] for r in suites) == 0 or any(r[k] for r in suites for k in ('failures','errors','skipped')):
        raise ValueError('Missing, failed or skipped tests: '+str(folder))
    return suites


def java_version(home):
    exe = home/'bin'/('java.exe' if os.name == 'nt' else 'java')
    result = subprocess.run([str(exe),'-version'],capture_output=True,text=True,check=True)
    text = result.stdout+result.stderr
    version = re.search(r'version "([^"]+)"',text).group(1)
    major = int(version.split('.')[1] if version.startswith('1.') else version.split('.')[0])
    if major not in (8,11,17,21):
        raise ValueError('Only the user-requested JDK 8, 11, 17, 21 are in scope')
    return exe, major, text.strip()


def class_versions(jar):
    base, mr = set(), {}
    with zipfile.ZipFile(jar) as archive:
        for name in archive.namelist():
            if not name.endswith('.class'):
                continue
            raw = archive.read(name)
            if raw[:4] != b'\xca\xfe\xba\xbe':
                raise ValueError('Invalid class')
            major = int.from_bytes(raw[6:8],'big')
            if name.startswith('META-INF/versions/'):
                release = name.split('/')[2]
                if major > int(release)+44:
                    raise ValueError('MR class exceeds declared partition')
                mr.setdefault(release,set()).add(major)
            else:
                base.add(major)
                if major > 52:
                    raise ValueError('Dependency requires newer than Java8: '+str(jar)+':'+name)
        if mr and b'Multi-Release: true' not in archive.read('META-INF/MANIFEST.MF'):
            raise ValueError('MR classes without manifest')
    return {'base_class_majors':sorted(base),'multi_release_majors':{k:sorted(v) for k,v in mr.items()}}


def run(command,cwd,env,log):
    with log.open('w') as out:
        result = subprocess.run([str(x) for x in command],cwd=cwd,env=env,stdout=out,stderr=subprocess.STDOUT,timeout=600)
    if result.returncode:
        print(log.read_text(errors='replace')[-14000:])
        raise RuntimeError('Java command failed; log: '+str(log))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--jdk',type=Path,action='append',help='Existing JDK home; repeat for a matrix')
    parser.add_argument('--matrix',action='store_true',help='Discover only existing 8/11/17/21 homes (HUIFU_JDK_N or SDKMAN)')
    parser.add_argument('--settings',type=Path,default=os.environ.get('HUIFU_SUBSCRIPTION_MAVEN_SETTINGS'))
    parser.add_argument('--output',type=Path,default=ROOT/'.tmp/subscription-java/runtime-results.json')
    args = parser.parse_args()
    if args.jdk:
        homes = [p.resolve() for p in args.jdk]
    elif args.matrix:
        homes = []
        for major in (8,11,17,21):
            configured = os.environ.get('HUIFU_JDK_'+str(major))
            candidates = [Path(configured)] if configured else sorted((Path.home()/'.sdkman/candidates/java').glob(str(major)+'.*'))
            if not candidates:
                raise ValueError('Existing JDK missing: '+str(major)+'; set HUIFU_JDK_'+str(major))
            homes.append(candidates[-1].resolve())
    else:
        home = os.environ.get('JAVA_HOME')
        homes = [Path(home).resolve() if home else Path(shutil.which('java') or '').resolve().parent.parent]
    runtimes = [java_version(p) for p in homes]
    if len({r[1] for r in runtimes})!=len(runtimes):
        raise ValueError('Duplicate JDK major')
    if args.matrix and {r[1] for r in runtimes}!={8,11,17,21}:
        raise ValueError('Incomplete requested matrix')
    scratch = ROOT/'.tmp/subscription-java/matrix'
    scratch.mkdir(parents=True,exist_ok=True)
    env = {k:v for k,v in os.environ.items() if k not in ('PRI_KEY','SYS_PUB_KEY','appId','projectNo','templateId','huifuId','host')}
    mvn = [str(DEMO/('mvnw.cmd' if os.name=='nt' else 'mvnw')),'-B','-ntp']
    mvn += ['-Pmaintainer-tests', '-Dsubscription.test.root='+str(ROOT/'tests/subscription')]
    if args.settings:
        mvn += ['-s',str(args.settings.resolve())]
    report = {'schema_version':1,'os':platform.platform(),'source_commit':subprocess.check_output(['git','rev-parse','HEAD'],cwd=ROOT,text=True).strip(),
              'source_files':source_files(),'live_gateway':False,'jdk_preparation':'existing installations only','builds':[],'same_artifact_runs':[]}
    for home,(java,major,version) in zip(homes,runtimes):
        build_env = dict(env,JAVA_HOME=str(home))
        log = scratch/f'jdk{major}-verify.log'
        command = [*mvn,'clean','verify']
        run(command,DEMO,build_env,log)
        suites = reports(DEMO/'target/surefire-reports')+reports(DEMO/'target/failsafe-reports')
        report['builds'].append({'jdk':major,'java_home':str(home),'runtime':version,'command':command,'cwd':str(DEMO),'exit_code':0,'tests':sum(s['tests'] for s in suites),'suites':suites,'log_sha256':sha(log)})
        print(f'PASS JDK {major} clean verify: {sum(s["tests"] for s in suites)} tests',flush=True)
    # Record dependencies from the final build, then freeze one binary for every runtime below.
    run([*mvn,'dependency:tree','-DoutputFile=target/dependency-tree.txt'],DEMO,build_env,scratch/'dependencies.log')
    runtime = scratch/'runtime'
    if runtime.exists():
        shutil.rmtree(runtime)
    runtime.mkdir()
    artifact = runtime/'java-subscription-pay-1.0.0.jar'
    shutil.copy2(DEMO/'target'/artifact.name,artifact)
    shutil.copytree(DEMO/'target/lib',runtime/'lib')
    shutil.copytree(DEMO/'target/test-classes',runtime/'test-classes')
    run([*mvn,'dependency:copy','-Dartifact=org.junit.platform:junit-platform-console-standalone:1.14.4','-DoutputDirectory='+str(runtime/'test-tools')],DEMO,build_env,scratch/'console.log')
    jars = [artifact,*sorted((runtime/'lib').glob('*.jar'))]
    report['artifact_sha256'] = sha(artifact)
    report['runtime_jars'] = {p.relative_to(runtime).as_posix():{'sha256':sha(p),**class_versions(p)} for p in jars}
    if report['runtime_jars'][artifact.name]['base_class_majors'] != [52]:
        raise ValueError('Own artifact must have class major 52')
    report['dependency_tree'] = (DEMO/'target/dependency-tree.txt').read_text()
    console = runtime/'test-tools/junit-platform-console-standalone-1.14.4.jar'
    cp = os.pathsep.join(str(p) for p in [console,artifact,runtime/'lib/*',runtime/'test-classes'])
    for home,(java,major,version) in zip(homes,runtimes):
        destination = scratch/f'jdk{major}-same-artifact'
        if destination.exists():
            shutil.rmtree(destination)
        command = [str(java),'-Dsubscription.artifact='+str(artifact),'-cp',cp,'org.junit.platform.console.ConsoleLauncher','execute','--disable-banner','--disable-ansi-colors','--scan-class-path','--include-classname=.*(?:Test|IT)','--include-package=com.huifu.subscription.util','--fail-if-no-tests','--details=summary','--reports-dir='+str(destination)]
        log = scratch/f'jdk{major}-runtime.log'
        run(command,runtime,dict(env,JAVA_HOME=str(home)),log)
        # Platform includes empty Vintage/Suite engines; require nonzero Jupiter and no skips/failures anywhere.
        suites = reports(destination)
        total = sum(s['tests'] for s in suites)
        if total != report['builds'][0]['tests']:
            raise ValueError('Same-artifact suite did not execute all tests')
        assert sha(artifact)==report['artifact_sha256']
        report['same_artifact_runs'].append({'jdk':major,'runtime':version,'artifact_sha256':sha(artifact),'command':command,'exit_code':0,'tests':total,'suites':suites,'log_sha256':sha(log)})
        print(f'PASS JDK {major} SAME artifact: {total} tests',flush=True)
    if source_files()!=report['source_files']:
        raise ValueError('Sources changed during tests; rerun before release')
    report['passed'] = True
    args.output.parent.mkdir(parents=True,exist_ok=True)
    args.output.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
    print('PASS Java build/runtime matrix; artifact '+report['artifact_sha256'])


if __name__=='__main__':
    main()
