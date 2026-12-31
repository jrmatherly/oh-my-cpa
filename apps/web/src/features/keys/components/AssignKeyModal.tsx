import React from 'react';
import { Field } from '@/shared/components/ui/field';
import type { Person } from '../../../shared/api/client';
import { AppModal } from '../../../shared/components/common/AppModal';
import { SearchSelect } from '../../../shared/components/common/SearchSelect';
import { useT } from '../../../shared/i18n';

interface AssignKeyModalProps {
  keyName: string;
  people: readonly Person[];
  isSaving: boolean;
  onCancel: () => void;
  onAssign: (personID: string) => void;
}

/** Chooses the owner of a key. Mount it while a key is being assigned. */
export const AssignKeyModal: React.FC<AssignKeyModalProps> = ({ keyName, people, isSaving, onCancel, onAssign }) => {
  const t = useT();
  const [personID, setPersonID] = React.useState<string>();
  const options = people.map((person) => ({
    value: person.id,
    label: person.name && person.email ? `${person.name} (${person.email})` : person.name || person.email || person.id,
  }));
  return (
    <AppModal
      open
      size="small"
      title={t('keys.assign_title', { key: keyName })}
      description={t('keys.assign_desc')}
      okText={t('keys.assign_ok')}
      confirmLoading={isSaving}
      okButtonProps={{ disabled: !personID }}
      onOk={() => personID && onAssign(personID)}
      onCancel={onCancel}
    >
      <Field label={t('keys.assign_person')}>
        <SearchSelect<string> label={t('keys.assign_person')} value={personID} onChange={setPersonID} options={options} showSearch={{ optionFilterProp: 'label' }} />
      </Field>
    </AppModal>
  );
};
