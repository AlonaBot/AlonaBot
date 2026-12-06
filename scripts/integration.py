"""运行 Core CLI 的独立端到端测试。"""

import argparse
from pathlib import Path
import subprocess


# main 在独立测试 module 中串行运行指定的端到端用例。
def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--run', default='.')
    parser.add_argument('--race', action='store_true')
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    # 托管 runner 的端到端包已超过 Go 缺省的 10 分钟总期限，包含组件冷构建。
    flags = ['-p', '1', '-timeout', '30m'] + (['-race'] if args.race else [])
    subprocess.run(['go', 'test', *flags, '-run', args.run, './...'], cwd=root / 'tests', check=True)


if __name__ == '__main__':
    main()
