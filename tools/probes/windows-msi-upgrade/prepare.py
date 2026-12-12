"""Prepare B's fault copy and independent Core manifests on the Linux author."""
import json
from pathlib import Path
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory

from trial import CODES, VERSIONS, REPO, digest, injection

sys.path.insert(0, str(REPO / 'packaging/windows/msi'))
import build


def manifest(tools, package, label, target):
    info = tools / 'build/tools/msiinfo'
    extract = tools / 'build/tools/msiextract'
    properties = {row[0]: row[1] for row in build.msi_table(info, package, 'Property')}
    sequence = {row[0]: row[2] for row in build.msi_table(info, package, 'InstallExecuteSequence')}
    if (properties.get('ProductCode') != CODES[label] or properties.get('ProductVersion') != VERSIONS[label]
            or properties.get('UpgradeCode') != build.guid(build.MACHINE_UPGRADE)
            or properties.get('ALLUSERS') != '1'
            or sequence.get('RemoveExistingProducts') != ('1501' if label == 'b' else None)):
        raise ValueError('unexpected trial package or upgrade scheduling')
    build.verify_scope(info, package, True, VERSIONS[label], upgrade_trial=True)
    target.mkdir()
    subprocess.run([extract, '-C', target, package], check=True, stdout=subprocess.DEVNULL)
    root = target / 'Sidravia'
    files = {p.relative_to(root).as_posix(): digest(p) for p in root.rglob('*') if p.is_file()}
    files.pop('Sidravia.exe', None)
    if set(files) != {'sidraviad.exe', 'sidraviactl.exe', 'sidraviamanager.exe', 'sidravia.layout',
                      'sidraviaupdater.exe', 'institution-profiles/jlu.json'}:
        raise ValueError('missing Core files')
    return dict(sha256=digest(package), files=files)


def main(tools, fixtures):
    sources = {key: fixtures / f'upgrade-{key}.msi' for key in CODES}
    with TemporaryDirectory(dir=fixtures) as tmp:
        work = Path(tmp)
        packages = {k: manifest(tools, path, k, work / k) for k, path in sources.items()}
        for name in ('sidraviad.exe', 'sidraviactl.exe'):
            if packages['a']['files'][name] == packages['b']['files'][name]:
                raise ValueError(f'undistinguishable trial file: {name}')
        # Stage B under the sibling injector's fixed input name.
        shutil.copyfile(sources['b'], work / 'machine.msi')
        injection.prepare(tools, work, product=CODES['b'])
        fault = work / 'rollback.msi'
        if manifest(tools, fault, 'b', work / 'fault')['files'] != packages['b']['files']:
            raise ValueError('injected copy differs from B')
        if any(digest(path) != packages[k]['sha256'] for k, path in sources.items()):
            raise ValueError('source MSI changed')
        with fault.open('rb') as src, (fixtures / 'upgrade-fault.msi').open('xb') as dst:
            shutil.copyfileobj(src, dst)
        with (fixtures / 'upgrade-files.json').open('x', encoding='utf-8') as output:
            json.dump(packages, output, sort_keys=True)


if __name__ == '__main__':
    main(Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve())
