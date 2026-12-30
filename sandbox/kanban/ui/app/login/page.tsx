import { ActionForm } from '@/components/ActionForm';
import { input } from '@/components/ui';
import { signIn, signUp } from '../actions';

export default function Login() {
  const account = (
    <>
      <label className="block text-sm">Email
        <input type="email" name="email" required autoComplete="email" className={input} />
      </label>
      <label className="block text-sm">Password
        <input type="password" name="password" required minLength={8} className={input} />
      </label>
    </>
  );
  return (
    <div className="mx-auto grid max-w-2xl gap-8 sm:grid-cols-2">
      <section>
        <h1 className="mb-3 text-lg font-semibold">Sign in</h1>
        <ActionForm action={signIn} submit="Sign in">{account}</ActionForm>
      </section>
      <section>
        <h2 className="mb-3 text-lg font-semibold">Create an account</h2>
        <ActionForm action={signUp} submit="Sign up">
          <label className="block text-sm">Name
            <input name="name" required maxLength={100} className={input} />
          </label>
          {account}
        </ActionForm>
      </section>
    </div>
  );
}
