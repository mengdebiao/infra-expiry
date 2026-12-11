#!/usr/bin/env python3
"""Preview or remove only successful, explicitly marked release verification instances."""
import argparse
import json
from pathlib import Path
from validation import Docker, cleanup


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', type=Path, required=True, help='private parent directory used by verify-release.py')
    parser.add_argument('--apply', action='store_true', help='remove listed successful verification resources; default is preview')
    args = parser.parse_args()
    print(json.dumps(cleanup(args.root, Docker(), args.apply), ensure_ascii=False, indent=2))


if __name__ == '__main__':
    main()
