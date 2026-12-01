#!/usr/bin/env python3
"""Regression probes for removed, undocumented open-subscription fields; never packaged in demos."""
import argparse
import json
import os
import subprocess
import tempfile
from datetime import date
from pathlib import Path
from validation_runtime import require_assertions_enabled

require_assertions_enabled()
ROOT=Path(__file__).resolve().parents[1]
FIELDS=['trx_device_info_str','trx_contract_info_str']
PYTHON=r'''
import json,os,sys,tempfile
from pathlib import Path
from unittest.mock import patch
sys.path.insert(0, str(Path(os.environ["SUBSCRIPTION_REPO"])/"tests/subscription/python"))
from fixture_util import FixtureUtil,sample
from demo.subscription_open_demo import main
from util.crypto_util import decode
demo=FixtureUtil();data=sample('subscription-open','request')
sensitive={k:'SYNTHETIC' for k in list(data) if k.endswith('_rsa')}
for k in sensitive:del data[k]
demo.client.open_subscription(data,sensitive)
assert not set(sys.argv[1:]) & decode(demo.transport.requests[-1][1])['data'].keys()
before=len(demo.transport.requests)
for field in sys.argv[1:]:
    try:demo.client.open_subscription(data|{field:'{}'},sensitive)
    except ValueError as e:assert str(e)=='Unknown request field'
    else:raise AssertionError('Removed field accepted')
try:demo.client.open_subscription(data,sensitive,{sys.argv[1]:'{}'})
except TypeError:pass
else:raise AssertionError('Third argument still accepted')
with tempfile.TemporaryDirectory() as tmp:
    f=Path(tmp)/'request.json';f.write_text(json.dumps({'data':data,'sensitive':sensitive,'extensions':{sys.argv[1]:'{}'}}))
    with patch('util.demo_util.ConfigUtil.from_env',return_value=demo.config),patch('util.demo_util.HttpUtil',side_effect=AssertionError('Transport reached before rejecting stale input')) as transport:
        # The CLI catches errors; checking the spy proves it rejected before transport construction.
        assert main(['--live','--request',str(f)])==1
        transport.assert_not_called()
assert len(demo.transport.requests)==before
print('PASS Python: two removed fields, obsolete argument and CLI input rejected before I/O')
'''
PHP=r'''<?php
require getenv('SUBSCRIPTION_REPO').'/tests/subscription/php/BootstrapTestUtil.php';
$env=SubscriptionDemo\Util\FixtureUtil::setup();$data=get_object_vars(SubscriptionDemo\Util\SampleDataUtil::make('subscription-open','request'));
$sensitive=[];foreach(array_keys($data) as $k){if(str_ends_with($k,'_rsa')){$sensitive[$k]='SYNTHETIC';unset($data[$k]);}}
$fields=json_decode(getenv('REMOVED_FIELDS'),true,512,JSON_THROW_ON_ERROR);
$env['client']->openSubscription($data,$sensitive);$n=count($env['transport']->requests);
$wire=json_decode($env['transport']->requests[$n-1]['body'],true,512,JSON_THROW_ON_ERROR);
foreach($fields as $f){
 if(array_key_exists($f,$wire['data']))throw new RuntimeException('Removed field sent');
 try{$env['client']->openSubscription($data+[$f=>'{}'],$sensitive);throw new RuntimeException('Removed field accepted');}
 catch(InvalidArgumentException $e){if(!str_starts_with($e->getMessage(),'Unknown request field:'))throw $e;}
}
try{$env['client']->openSubscription($data,$sensitive,[$fields[0]=>'{}']);throw new RuntimeException('Third argument accepted');}
catch(InvalidArgumentException $e){if(!str_contains($e->getMessage(),'Only business data'))throw $e;}
$file=tempnam(sys_get_temp_dir(),'kac-removed-');file_put_contents($file,json_encode(['data'=>$data,'sensitive'=>$sensitive,'extensions'=>[$fields[0]=>'{}']]));
// Execute the public CLI in a child process: it now reports a safe error and exits 1.
// Supply valid synthetic credentials and watch a loopback listener to prove no network I/O.
$listener=stream_socket_server('tcp://127.0.0.1:0',$errno,$error);
if(!$listener)throw new RuntimeException('Probe listener failed');
try{
 $childEnv=array_merge(getenv(),['host'=>stream_socket_get_name($listener,false),
  'appId'=>'DEMO-SYSTEM','PRI_KEY'=>$env['config']->PRI_KEY,'SYS_PUB_KEY'=>$env['platformPublic']]);
 $child=proc_open([PHP_BINARY,getenv('SUBSCRIPTION_REPO').'/demos/php-subscription-pay/demo/SubscriptionOpenDemo.php','--live','--request',$file],
  [1=>['pipe','w'],2=>['pipe','w']],$pipes,null,$childEnv);
 $stdout=stream_get_contents($pipes[1]);$stderr=stream_get_contents($pipes[2]);fclose($pipes[1]);fclose($pipes[2]);
 if(proc_close($child)!==1||$stdout!==''||!str_contains($stderr,'配置或请求参数有误'))throw new RuntimeException('Stale CLI input not rejected');
 if(@stream_socket_accept($listener,0)!==false)throw new RuntimeException('Stale CLI input reached network');
}finally{fclose($listener);unlink($file);}
if(count($env['transport']->requests)!==$n)throw new RuntimeException('Invalid request reached transport');
echo "PASS PHP: two removed fields, obsolete argument and CLI input rejected before I/O\n";
'''
JAVA=r'''
import com.huifu.subscription.util.*;
import java.util.*;
public class RemovedFieldsProbe {
 public static void main(String[] fields) throws Exception {
  FixtureUtil demo=new FixtureUtil();Map<String,Object> req=demo.request("subscription-open");FixtureUtil.invoke(demo.client,"subscription-open",req);
  int n=demo.transport.requests.size();Map<String,Object> data=JsonUtil.object(req.get("data"));
  Map<String,Object> sent=JsonUtil.object(JsonUtil.object(JsonUtil.parse(JsonUtil.string(demo.transport.requests.get(n-1).get("body")))).get("data"));
  for(String field:fields){
   if(sent.containsKey(field))throw new AssertionError("Removed field sent");
   data.put(field,"{}");
   try{FixtureUtil.invoke(demo.client,"subscription-open",req);throw new AssertionError("Removed field accepted");}
   catch(IllegalArgumentException e){if(!e.getMessage().equals("Unknown request field"))throw e;}finally{data.remove(field);}
  }
  try{SubscriptionClientUtil.class.getMethod("openSubscription",Map.class,Map.class,Map.class);throw new AssertionError("Third argument still available");}
  catch(NoSuchMethodException expected){}
  req.put("extensions",JsonUtil.map(fields[0],"{}"));
  try{new DemoUtil(req,demo.config,demo.transport);throw new AssertionError("Stale input accepted");}
  catch(IllegalArgumentException e){if(!e.getMessage().equals("Request file requires data and known keys"))throw e;}
  if(demo.transport.requests.size()!=n)throw new AssertionError("Invalid request reached transport");
  System.out.println("PASS Java: two removed fields, obsolete overload and live request-file context rejected before I/O");
 }
}'''


def main():
    p=argparse.ArgumentParser();p.add_argument('--python',required=True);p.add_argument('--php',default='php');p.add_argument('--java-matrix',type=Path,required=True);p.add_argument('--output',type=Path,required=True);args=p.parse_args()
    args.python=str(Path(args.python).resolve())
    env={k:v for k,v in os.environ.items() if k not in ('PRI_KEY','SYS_PUB_KEY','appId','projectNo','templateId','huifuId','host')}
    env["SUBSCRIPTION_REPO"]=str(ROOT)
    results=[]
    def run(command,*,cwd=ROOT,stdin=None,environment=env):
        proc=subprocess.run([str(x) for x in command],cwd=cwd,env=environment,input=stdin,capture_output=True,text=True,timeout=90)
        if proc.returncode:raise RuntimeError(proc.stdout+proc.stderr)
        results.append({'command':[str(x) for x in command if x not in (PYTHON,JAVA)],'exit_code':0,'stdout':proc.stdout.strip()});print(proc.stdout.strip(),flush=True)
    run([args.python,'-B','-c',PYTHON,*FIELDS],cwd=ROOT/'demos/python-subscription-pay')
    run([args.php],stdin=PHP,environment=dict(env,REMOVED_FIELDS=json.dumps(FIELDS),SUBSCRIPTION_REPO=str(ROOT)))
    matrix=json.loads(args.java_matrix.read_text());assert matrix['passed']
    cp=os.pathsep.join(str(x) for x in [ROOT/'demos/java-subscription-pay/target/java-subscription-pay-1.0.0.jar',ROOT/'demos/java-subscription-pay/target/lib/*',ROOT/'demos/java-subscription-pay/target/test-classes'])
    with tempfile.TemporaryDirectory(prefix='kac-removed-probe-') as tmp:
        source=Path(tmp)/'RemovedFieldsProbe.java';source.write_text(JAVA)
        home=Path(next(r['java_home'] for r in matrix['builds'] if r['jdk']==21))
        run([home/'bin/javac','--release','8','-encoding','UTF-8','-cp',cp,'-d',tmp,source])
        for runtime in matrix['builds']:
            run([Path(runtime['java_home'])/'bin/java','-cp',tmp+os.pathsep+cp,'RemovedFieldsProbe',*FIELDS])
    report={'date':date.today().isoformat(),'passed':True,'removed_fields':FIELDS,'checks':'Each runtime rejects both fields in data, the obsolete method signature, and stale request-file/dispatch configuration before transport; valid open requests still succeed','live_gateway':False,'runs':results}
    args.output.parent.mkdir(parents=True,exist_ok=True);args.output.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')


if __name__=='__main__':main()
