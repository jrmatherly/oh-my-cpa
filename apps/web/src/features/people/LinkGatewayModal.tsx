import React from 'react';
import { Button } from '@/shared/components/ui/button';
import { Field } from '@/shared/components/ui/field';
import { Input } from '@/shared/components/ui/input';
import { ApiError, apiErrorCode, describeError } from '../../shared/api/client';
import { AppModal } from '../../shared/components/common/AppModal';
import { ConfirmAction, type ConfirmActionProps } from '../../shared/components/common/ConfirmAction';
import { useT } from '../../shared/i18n';

interface ConfirmMoveProps extends Pick<ConfirmActionProps, 'open' | 'onOpenChange' | 'disabled' | 'onConfirm' | 'children'> {
  name: string;
  ownerName: string;
  identity: string;
}

/** Asks before a gateway identity goes from its owner to somebody else. */
export const ConfirmMove: React.FC<ConfirmMoveProps> = ({ name, ownerName, identity, ...props }) => {
  const t = useT();
  return (
    <ConfirmAction
      title={t('people.move_title', { name })}
      description={<><p>{t('people.move_owner', { name: ownerName, identity })}</p><p>{t('people.move_past', { name })}</p></>}
      confirmLabel={t('people.move')}
      {...props}
    />
  );
};

interface LinkGatewayModalProps {
  name: string;
  nameOfID: (id: string) => string;
  onLink: (identity: string, isMove: boolean) => Promise<unknown>;
  onClose: () => void;
}

/** Links a gateway identity by hand. Mount it while one is being linked. */
export const LinkGatewayModal: React.FC<LinkGatewayModalProps> = ({ name, nameOfID, onLink, onClose }) => {
  const t = useT();
  const [identity, setIdentity] = React.useState('');
  const [ownerID, setOwnerID] = React.useState('');
  const [error, setError] = React.useState<string>();
  const [isSaving, setIsSaving] = React.useState(false);
  const inputRef = React.useRef<HTMLInputElement>(null);

  const link = async (isMove: boolean) => {
    if (!identity.trim() || isSaving) return;
    setIsSaving(true);
    setError(undefined);
    try {
      await onLink(identity, isMove);
      onClose();
    } catch (cause) {
      if (cause instanceof ApiError && apiErrorCode(cause) === 'gateway_identity_owned') setOwnerID((cause.data as { owner_id: string }).owner_id);
      else setError(t('people.change_failed', { err: describeError(cause) }));
    } finally {
      setIsSaving(false);
    }
  };

  return (
    <AppModal
      open
      size="small"
      title={t('people.link_title', { name })}
      description={t('people.link_desc')}
      isDismissible={!isSaving}
      onCancel={onClose}
      initialFocus={inputRef}
      footer={(
        <>
          <Button disabled={isSaving} onClick={onClose}>{t('common.cancel')}</Button>
          {/* The server knows whether there is somebody to ask about, so opening sends the request first. */}
          <ConfirmMove
            name={name}
            ownerName={nameOfID(ownerID)}
            identity={identity.trim()}
            open={ownerID !== ''}
            onOpenChange={(isOpen) => (isOpen ? void link(false) : setOwnerID(''))}
            onConfirm={() => link(true)}
          >
            <Button variant="primary" loading={isSaving} disabled={!identity.trim()}>{t('people.link_ok')}</Button>
          </ConfirmMove>
        </>
      )}
    >
      <Field label={t('people.link_identity')} htmlFor="gateway-identity" error={error}>
        <Input
          id="gateway-identity"
          value={identity}
          // The answer is about the text that was sent.
          readOnly={isSaving}
          ref={inputRef}
          autoCapitalize="off"
          autoComplete="off"
          spellCheck={false}
          onChange={(event) => {
            setIdentity(event.target.value);
            setOwnerID(''); // the question names the owner of the earlier text
          }}
          onPressEnter={() => void link(false)}
        />
      </Field>
    </AppModal>
  );
};
