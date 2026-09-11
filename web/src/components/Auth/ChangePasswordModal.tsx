import { useState } from 'react';
import { Modal, Form, Input, message } from 'antd';
import { LockOutlined } from '@ant-design/icons';
import { changePassword } from '../../api/auth';

interface ChangePasswordModalProps {
  open: boolean;
  onCancel: () => void;
  onSuccess?: () => void;
}

export default function ChangePasswordModal({ open, onCancel, onSuccess }: ChangePasswordModalProps) {
  const [form] = Form.useForm();
  const [submitting, setSubmitting] = useState(false);

  const handleSubmit = async () => {
    try {
      const values = await form.validateFields();
      setSubmitting(true);
      await changePassword(values.old_password, values.new_password);
      message.success('密码修改成功，请牢记您的新密码！');
      form.resetFields();
      if (onSuccess) onSuccess();
      onCancel();
    } catch (err: unknown) {
      if (err && typeof err === 'object' && 'errorFields' in err) {
        // 表单前端校验未通过
        return;
      }
      message.error(`修改失败：${err instanceof Error ? err.message : '原密码错误或网络异常'}`);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      title="修改个人密码"
      open={open}
      onCancel={() => {
        form.resetFields();
        onCancel();
      }}
      onOk={handleSubmit}
      confirmLoading={submitting}
      okText="确认修改"
      cancelText="取消"
      destroyOnClose
    >
      <Form form={form} layout="vertical" style={{ marginTop: 16 }}>
        <Form.Item
          name="old_password"
          label="当前旧密码"
          rules={[{ required: true, message: '请输入当前旧密码' }]}
        >
          <Input.Password
            prefix={<LockOutlined style={{ color: 'rgba(255, 255, 255, 0.45)' }} />}
            placeholder="请输入当前正在使用的密码"
          />
        </Form.Item>

        <Form.Item
          name="new_password"
          label="新密码"
          rules={[
            { required: true, message: '请输入新密码' },
            { min: 6, message: '新密码长度至少为 6 位' },
          ]}
        >
          <Input.Password
            prefix={<LockOutlined style={{ color: 'rgba(255, 255, 255, 0.45)' }} />}
            placeholder="请输入新密码（不少于 6 位）"
          />
        </Form.Item>

        <Form.Item
          name="confirm_password"
          label="确认新密码"
          dependencies={['new_password']}
          rules={[
            { required: true, message: '请再次输入新密码' },
            ({ getFieldValue }) => ({
              validator(_, value) {
                if (!value || getFieldValue('new_password') === value) {
                  return Promise.resolve();
                }
                return Promise.reject(new Error('两次输入的新密码不一致'));
              },
            }),
          ]}
        >
          <Input.Password
            prefix={<LockOutlined style={{ color: 'rgba(255, 255, 255, 0.45)' }} />}
            placeholder="请再次输入新密码以确认"
          />
        </Form.Item>
      </Form>
    </Modal>
  );
}
