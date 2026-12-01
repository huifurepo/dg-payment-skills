<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;

/** Exact inbound decimal token; never passes through a PHP float. */
final readonly class DecimalNumberUtil
{
    public function __construct(public string $lexeme)
    {
        if (strlen($lexeme)>128 || !preg_match('/^-?(?:0|[1-9][0-9]*)\.[0-9]+$/D', $lexeme) ||
            ($lexeme[0]==='-' && trim(substr($lexeme,1),'0.')==='')) {
            throw new \UnexpectedValueException('Unsupported response decimal (plain notation, no negative zero, maximum 128 bytes)');
        }
    }

    /** Match Fastjson BigDecimal.toString, including its small-number exponent threshold. */
    public function canonical(): string
    {
        $negative=$this->lexeme[0]==='-';
        [$whole,$fraction]=explode('.',ltrim($this->lexeme,'-'));
        $digits=ltrim($whole.$fraction,'0');
        if ($digits==='') { $digits='0'; }
        $adjusted=strlen($digits)-strlen($fraction)-1;
        if ($adjusted>=-6) { return $this->lexeme; }
        return ($negative?'-':'').$digits[0].(strlen($digits)>1?'.'.substr($digits,1):'').'E'.$adjusted;
    }
}
