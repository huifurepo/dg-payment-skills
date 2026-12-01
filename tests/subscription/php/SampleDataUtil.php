<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;
use SubscriptionDemo\Util\ContractUtil;
/** Synthetic offline fixtures only; not valid customer or production configuration. */
final class SampleDataUtil
{
    public static function make(string $slug,string $direction): \stdClass
    {
        $values=['req_seq_id'=>'DEMO0001','req_date'=>'20261108','org_req_seq_id'=>'DEMO-ORIGINAL',
            'refund_seq_id'=>'DEMO-REFUND','project_no'=>'DEMO-PROJECT','user_no'=>'DEMO-USER',
            'multi_period_no'=>'DEMO-CONTRACT','bill_no'=>'DEMO-BILL','template_id'=>'DEMO-TEMPLATE',
            'resp_code'=>'00000000','bind_status'=>$slug==='multiperiod-query'?'Y':'S',
            'trans_stat'=>'S','status'=>'WAIT_CHARGE','pay_status'=>'S',
            'msg_type'=>ContractUtil::get($slug)['msg_type'],'card_name'=>'离线演示','bank_id'=>'00000000',
            'sms_notification_type'=>'2','size'=>'00000001',
            'multi_period_status'=>'PROCESS',
            'hf_req_id'=>'DEMO-ICS-REFUND','org_hf_req_id'=>'DEMO-PAYMENT','ticket_id'=>'DEMO-TICKET',
            'msg_body'=>'演示商户扣费预通知 1.00元（仅离线示例）'];
        if ($slug==='sms-send-record') { $values['status']='S'; }
        $obj=new \stdClass();
        foreach (ContractUtil::get($slug)['fields'] as $f) {
            if ($f['direction']!==$direction || str_contains($f['path'],'[].') || !in_array($f['required'],['必填','Y'],true)) { continue; }
            $name=$f['name'];
            if ($f['container']==='array') { $obj->{$name}=[];continue; }
            $obj->{$name}=$values[$name] ?? (str_contains($name,'amt') ? '1.00' : (str_contains($f['description'],'yyyyMMdd') || $name==='send_time' ? ($f['length']===14?'20261108120000':'20261108') : ($f['fixed'] ? str_repeat('1',$f['length']) : 'DEMO')));
        }
        return $obj;
    }
}
