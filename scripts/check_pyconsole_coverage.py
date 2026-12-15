#!/usr/bin/env python3
"""check-pyconsole-coverage — 确认所有打印中文的 Python 脚本都做了编码加固。

为什么需要这个检查：Windows 编码问题**只在 Windows 上暴露**，而 CI 全部跑在
ubuntu-latest。也就是说 CI 绿了不代表这些脚本在 Windows 上能跑——本项目已经
因此吃过一次亏（一个自测脚本在 Windows 上直接 UnicodeEncodeError 崩掉，
而 CI 一直是绿的）。

本检查把「脚本打印中文 ⇒ 必须加固」变成可执行断言，两个方向：
  1. 每个含中文输出的 scripts/*.py 都必须 import pyconsole 并调用 harden_stdio()；
  2. 加固必须写在合法位置：`from __future__ import annotations` 之前插入
     import 会直接 SyntaxError，而且**报错发生在加固生效之前**，脚本连
     中文提示都打不出来。

故意不检查的非目标：纯 ASCII 脚本不需要加固（没有中文就没有编码风险），
但含中文却没有 print 的脚本（只有注释/文档字符串）也不强制——注释不进
输出流，不会触发编码错误。判断依据是「有中文且会 print」。

用法：python3 scripts/check_pyconsole_coverage.py
退出码 0 = 全部加固；1 = 有脚本漏加固或位置错误。
"""
import ast
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

from pyconsole import harden_stdio  # noqa: E402

harden_stdio()

SCRIPTS = Path(__file__).resolve().parent


def has_cjk(text: str) -> bool:
    return any('\u4e00' <= ch <= '\u9fff' for ch in text)


def first_statement_after_docstring(tree: ast.Module):
    body = tree.body
    if body and isinstance(body[0], ast.Expr) and isinstance(getattr(body[0], 'value', None), ast.Constant) \
            and isinstance(body[0].value.value, str):
        body = body[1:]
    return body[0] if body else None


def main() -> int:
    failures = []
    checked = 0
    for path in sorted(SCRIPTS.glob('*.py')):
        if path.name in ('pyconsole.py', 'check_pyconsole_coverage.py'):
            continue
        src = path.read_text(encoding='utf-8')
        if not has_cjk(src):
            continue
        try:
            tree = ast.parse(src)
        except SyntaxError as e:
            failures.append(f'{path.name}: SyntaxError at line {e.lineno}: {e.msg}')
            continue
        # 这个脚本会不会往 stdout/stderr 写东西？
        prints = any(
            isinstance(node, ast.Call) and (
                (isinstance(node.func, ast.Name) and node.func.id == 'print')
                or (isinstance(node.func, ast.Attribute)
                    and isinstance(node.func.value, ast.Name)
                    and node.func.value.id in ('sys', 'out', 'err')
                    and node.func.attr in ('write', 'writelines'))
            )
            for node in ast.walk(tree)
        )
        if not prints:
            continue
        checked += 1

        # 条件 1：必须真的调用 harden_stdio()
        # 两种导入写法都合法：`from pyconsole import harden_stdio` 和
        # `import pyconsole` + `pyconsole.harden_stdio()`。
        imports_pyconsole = any(
            (isinstance(n, ast.ImportFrom) and n.module == 'pyconsole')
            or (isinstance(n, ast.Import) and any(a.name == 'pyconsole' for a in n.names))
            for n in ast.walk(tree)
        )
        calls_harden = any(
            (isinstance(n, ast.Call) and isinstance(n.func, ast.Name) and n.func.id == 'harden_stdio')
            or (isinstance(n, ast.Call) and isinstance(n.func, ast.Attribute)
                and n.func.attr == 'harden_stdio')
            for n in ast.walk(tree)
        )
        if not imports_pyconsole:
            failures.append(f'{path.name}: prints Chinese but does not import pyconsole '
                            f'(will UnicodeEncodeError under a non-UTF-8 console)')
            continue
        if not calls_harden:
            failures.append(f'{path.name}: imports pyconsole but never calls harden_stdio()')
            continue

        # 条件 2：加固必须真的能执行到，且不能把 __future__ 挤到后面。
        # 唯一硬性规则是「__future__ 若存在，必须是第一个语句」——否则 SyntaxError，
        # 而那个错误发生在加固生效之前，脚本连中文提示都打不出来。
        first = first_statement_after_docstring(tree)
        if first is not None and isinstance(first, ast.ImportFrom) and first.module != '__future__':
            # 第一个语句不是 __future__，还要确认 __future__ 没有出现在后面。
            later_future = any(
                isinstance(n, ast.ImportFrom) and n.module == '__future__' for n in ast.walk(tree)
            )
            if later_future:
                failures.append(
                    f'{path.name}: `from __future__` is not the first statement — '
                    f'a guard inserted before it is a SyntaxError'
                )

    if failures:
        for f in failures:
            print(f'FAIL {f}')
        print(f'\npyconsole-coverage: {len(failures)} FAIL ({checked} Chinese-printing scripts checked)')
        return 1
    print(f'pyconsole-coverage: {checked} Chinese-printing scripts all hardened')
    return 0


if __name__ == '__main__':
    sys.exit(main())
