"""Exact inbound decimal tokens; no binary floating point or implicit request coercion."""
from dataclasses import dataclass
from decimal import Decimal
import re


@dataclass(frozen=True)
class DecimalNumberUtil:
    lexeme: str

    def __post_init__(self):
        if (type(self.lexeme) is not str or len(self.lexeme)>128 or
                not re.fullmatch(r'-?(?:0|[1-9][0-9]*)\.[0-9]+', self.lexeme) or
                self.lexeme.startswith('-') and not self.lexeme[1:].strip('0.')):
            raise ValueError('Unsupported response decimal (plain notation, no negative zero, maximum 128 bytes)')

    def canonical(self):
        # Construction/string conversion is exact and independent of arithmetic precision.
        return str(Decimal(self.lexeme))
