"""运行 Core CLI 的独立端到端测试。"""

import argparse
from pathlib import Path
import subprocess

# 反复编译组件工程的用例，其余用例都归入 runtime 组，新增用例不会漏跑。
TOOLCHAIN_TESTS = '^(TestDevelopment(CLI|Console|Example|Reload)|TestExternalResourceBuild|TestPluginStorageCLI)$'


# main 在独立测试 module 中串行运行指定的端到端用例。
def main():
    parser = argparse.ArgumentParser()
    selection = parser.add_mutually_exclusive_group()
    selection.add_argument('--run', default='.')
    selection.add_argument('--group', choices=['toolchain', 'runtime'])
    parser.add_argument('--race', action='store_true')
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    selected = {
        'toolchain': ['-run', TOOLCHAIN_TESTS],
        'runtime': ['-skip', TOOLCHAIN_TESTS],
    }.get(args.group, ['-run', args.run])
    # 托管 runner 的端到端包已超过 Go 缺省的 10 分钟总期限，包含组件冷构建。
    # 用例在子进程里编译 Core，Go 无法据此判断测试结果缓存是否过期，因此每次实际运行。
    flags = ['-count=1', '-p', '1', '-timeout', '30m'] + (['-race'] if args.race else [])
    subprocess.run(['go', 'test', *flags, *selected, './...'], cwd=root / 'tests', check=True)


if __name__ == '__main__':
    main()
