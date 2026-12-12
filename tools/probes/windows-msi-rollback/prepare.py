"""Inject a post-execution failure into a copy of the hosted MSI fixture."""
from hashlib import sha256
from pathlib import Path
import shutil
import subprocess
import sys
import uuid

PRODUCT = '{C4EF4D91-3E7A-5D42-A8E8-0C5077A74CA6}'  # hosted x64 fixture 0.8.1
FAULT = 'AbortAfterServiceScript'


def digest(path):
    with path.open('rb') as stream:
        return sha256(stream.read()).hexdigest()


def prepare(tools, fixtures, product=PRODUCT):
    info, edit = (tools / 'build/tools' / name for name in ('msiinfo', 'msibuild'))
    source, package = fixtures / 'machine.msi', fixtures / 'rollback.msi'

    def table(msi, name):
        lines = subprocess.check_output([info, 'export', msi, name], text=True).splitlines()
        return {line.split('\t')[0]: line.split('\t')[1:] for line in lines[3:]}

    original = digest(source)
    properties = table(source, 'Property')
    if properties.get('ProductCode') != [product] or properties.get('ALLUSERS') != ['1']:
        raise ValueError('unexpected machine test fixture')
    sequence = table(source, 'InstallExecuteSequence')
    actions = table(source, 'CustomAction')
    if ('InstallExecute' in sequence or FAULT in sequence or FAULT in actions
            or sequence['InstallFinalize'][1] != '6600'
            or any(6500 <= int(row[1]) < 6600 for row in sequence.values())):
        raise ValueError('unexpected fixture scheduling')
    with source.open('rb') as src, package.open('xb') as dst:
        shutil.copyfileobj(src, dst)
    # Execute all queued changes while the MSI transaction is still open.
    package_code = '{' + str(uuid.uuid4()).upper() + '}'
    subprocess.run([edit, package,
                    '-q', 'INSERT INTO InstallExecuteSequence (Action, Sequence) VALUES (\'InstallExecute\',6500)',
                    '-q', f"INSERT INTO CustomAction (Action, Type, Target) VALUES ('{FAULT}',19,'Rollback probe.')",
                    '-q', f"INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES "
                          f"('{FAULT}','SIDRAVIA_TEST_FAIL = 1',6501)",
                    '-s', 'Sidravia rollback probe', 'Sidravia', 'x64;1033', package_code], check=True)
    sequence.update(InstallExecute=['', '6500'], **{FAULT: ['SIDRAVIA_TEST_FAIL = 1', '6501']})
    actions[FAULT] = ['19', '', 'Rollback probe.', '']
    if (digest(source) != original or table(package, 'InstallExecuteSequence') != sequence
            or table(package, 'CustomAction') != actions or table(package, 'Property') != properties
            or package_code not in subprocess.check_output([info, 'suminfo', package], text=True).upper()):
        raise ValueError('rollback fixture differs from intended changes')
    for name in ('Component', 'ServiceInstall', 'ServiceControl', 'File', 'Upgrade'):
        if table(package, name) != table(source, name):
            raise ValueError(f'altered fixture table: {name}')
    print(f'rollback={digest(package)} parent={original}')


if __name__ == '__main__':
    prepare(Path(sys.argv[1]), Path(sys.argv[2]))
