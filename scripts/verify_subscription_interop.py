#!/usr/bin/env python3
"""Execute the original Java RSA utility against PHP and Python with temporary synthetic keys."""
import argparse
import json
import os
import subprocess
import tempfile
import sys
from pathlib import Path

ROOT=Path(__file__).resolve().parents[1]
JAVA=r'''
import com.huifu.ssproxy.util.common.rsa.RsaUtils;
import com.alibaba.fastjson.*;
import java.nio.file.*;
import java.util.*;
public class SubscriptionInterop {
 public static void main(String[] args) throws Exception {
  Path root=Paths.get(args[0]);
  String pri=Files.readString(root.resolve("private.pem")).replaceAll("-----[^-]+-----", "").replaceAll("\\s", "");
  String pub=Files.readString(root.resolve("public.pem")).replaceAll("-----[^-]+-----", "").replaceAll("\\s", "");
  JSONObject input=JSON.parseObject(Files.readString(root.resolve("php.json")));
  List<String> canonical=new ArrayList<>();
  for(Object raw:input.getJSONArray("inputs")) canonical.add(RsaUtils.sort4JsonString((String)raw));
  if(!RsaUtils.verify(canonical.get(0),pub,input.getString("signature"))) throw new RuntimeException("PHP signature rejected");
  if(!"synthetic 中文".equals(RsaUtils.decrypt(input.getString("cipher"),pri))) throw new RuntimeException("PHP cipher rejected");
  Map<String,Object> result=new LinkedHashMap<>();result.put("canonical",canonical);
  result.put("signature",RsaUtils.sign(canonical.get(0),pri));result.put("cipher",RsaUtils.encrypt("synthetic 中文",pub));
  Files.writeString(root.resolve("java.json"),JSON.toJSONString(result));
 }
}'''

def main():
    p=argparse.ArgumentParser();p.add_argument('--fastjson',type=Path,required=True);p.add_argument('--hutool',type=Path,required=True);p.add_argument('--image',default='php:8.3-cli');p.add_argument('--python',default=sys.executable)
    p.add_argument('--new-java-classpath',help='Built new Demo JAR, lib/* and test-classes containing InteropTestUtil')
    p.add_argument('--php',help='Use an existing PHP executable instead of a Docker image')
    p.add_argument('--output',type=Path)
    args=p.parse_args()
    if '/' in args.python or '\\' in args.python: args.python=str(Path(args.python).absolute())
    if args.php and ('/' in args.php or '\\' in args.php): args.php=str(Path(args.php).absolute())
    scratch=ROOT/'.tmp/subscription-build';scratch.mkdir(parents=True,exist_ok=True)
    with tempfile.TemporaryDirectory(dir=scratch) as tmp:
        folder=Path(tmp);source=folder/'SubscriptionInterop.java';source.write_text(JAVA)
        cp=os.pathsep.join(str(x.resolve()) for x in (args.fastjson,args.hutool))
        original=ROOT/'maintainer-contracts/official-sources/subscription/2026-11-08/RsaUtils.java'
        subprocess.run(['javac','-encoding','UTF-8','-cp',cp,'-d',tmp,str(original),str(source)],check=True)
        docker=['docker','run','--rm','--network','none','--user',f'{os.getuid()}:{os.getgid()}','-v',f'{ROOT}:/repo','-w','/repo/demos/php-subscription-pay',args.image,'php','/repo/tests/subscription/php/interop.php']
        inside='/repo/'+folder.relative_to(ROOT).as_posix()
        if args.php:
            docker=[args.php,str(ROOT/'tests/subscription/php/interop.php')]
            inside=tmp
        subprocess.run([*docker,'generate',inside],check=True)
        subprocess.run(['java','-cp',tmp+os.pathsep+cp,'SubscriptionInterop',tmp],check=True)
        subprocess.run([*docker,'verify',inside],check=True)
        # Python independently verifies both outputs, then PHP and original Java verify Python.
        python_code = r'''
import base64,json,sys
from pathlib import Path
from cryptography.hazmat.primitives.asymmetric import padding
from util import crypto_util as crypto
folder=Path(sys.argv[1])
php=json.loads((folder/'php.json').read_text())
java=json.loads((folder/'java.json').read_text())
private=crypto.private_key((folder/'private.pem').read_bytes())
public=crypto.public_key((folder/'public.pem').read_bytes())
canonical=[crypto.canonical(crypto.decode(raw)) for raw in php['inputs']]
for other in (php,java):
    if canonical!=other['canonical']: raise ValueError('Python canonical bytes differ')
    if not crypto.verify(canonical[0],other['signature'],public): raise ValueError('Python rejected signature')
    if private.decrypt(base64.b64decode(other['cipher']),padding.PKCS1v15()).decode()!='synthetic 中文': raise ValueError('Python decrypt differs')
output={'inputs':php['inputs'],'canonical':canonical,'signature':crypto.sign(canonical[0],private),'cipher':crypto.encrypt('synthetic 中文',public)}
(folder/'python.json').write_text(json.dumps(output,ensure_ascii=False))
'''
        subprocess.run([args.python,'-B','-c',python_code,tmp],cwd=ROOT/'demos/python-subscription-pay',check=True)
        new_java_result=None
        if args.new_java_classpath:
            # Preserve each implementation's bytes before the legacy compatibility steps reuse filenames.
            snapshots={name:json.loads((folder/file).read_text()) for name,file in [('PHP','php.json'),('OriginalJava','java.json'),('Python','python.json')]}
            for value in snapshots.values():value['inputs']=snapshots['PHP']['inputs']
            command=['java','-cp',args.new_java_classpath,'com.huifu.subscription.util.InteropTestUtil',tmp]
            directions=[]
            for name,value in snapshots.items():
                (folder/'interop-input.json').write_text(json.dumps(value,ensure_ascii=False))
                subprocess.run([*command,'interop-input.json','new-java.json'],check=True)
                directions.append(name+' -> NewJava')
            new_java_result=json.loads((folder/'new-java.json').read_text())
            (folder/'java.json').write_text(json.dumps(new_java_result,ensure_ascii=False))
            subprocess.run([*docker,'verify',inside],check=True)
            directions.append('NewJava -> PHP')
            subprocess.run([args.python,'-B','-c',python_code,tmp],cwd=ROOT/'demos/python-subscription-pay',check=True)
            directions.append('NewJava -> Python')
            (folder/'php.json').write_text(json.dumps(new_java_result,ensure_ascii=False))
            subprocess.run(['java','-cp',tmp+os.pathsep+cp,'SubscriptionInterop',tmp],check=True)
            directions.append('NewJava -> OriginalJava')
            (folder/'php.json').write_text(json.dumps(snapshots['PHP'],ensure_ascii=False))
        (folder/'java.json').write_bytes((folder/'python.json').read_bytes())
        subprocess.run([*docker,'verify',inside],check=True)
        (folder/'php.json').write_bytes((folder/'python.json').read_bytes())
        subprocess.run(['java','-cp',tmp+os.pathsep+cp,'SubscriptionInterop',tmp],check=True)
        result={'languages':['Java','PHP','Python'],'canonical_vectors_all_three':5,'all_pair_signature_directions':6,'all_pair_encryption_directions':6,'java_php_canonical_vectors':len(json.loads((folder/'php.json').read_text())['inputs']),'signature_directions':2,'encryption_directions':2,'image':args.image,'passed':True}
        if new_java_result is not None:
            result.update(implementations=['OriginalJava','NewJava','PHP','Python'],new_java_directions=directions,all_implementation_pair_signature_directions=12,all_implementation_pair_encryption_directions=12,new_java_classpath=args.new_java_classpath)
        if args.php:
            result['image']=None
            result['php_executable']=args.php
            result['php_version']=subprocess.check_output([args.php,'-r','echo PHP_VERSION;'],text=True).strip()
        reference=json.loads((folder/'java.json').read_text())
        inputs=json.loads((folder/'php.json').read_text())['inputs']
        result['vectors']=[{'input':raw,'canonical':expected} for raw,expected in zip(inputs,reference['canonical'],strict=True)]
        print('PASS Java/PHP/Python: 5 canonical vectors; 6 signature and 6 encryption directions')
        destination=args.output or scratch/'interop-result.json'
        destination.parent.mkdir(parents=True,exist_ok=True)
        destination.write_text(json.dumps(result,indent=2)+'\n')
        if new_java_result is not None: print('PASS NewJava with PHP/Python/OriginalJava: 6 additional signature and encryption directions')

if __name__=='__main__':main()
